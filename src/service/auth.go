package service

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// SvcLogin logs in the user in the request, see login.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Login request from the client
//
// # Returns
//
//   - *gennoauth.LoginResponse: The session token, or the problems that are safe to send to the client. Never nil.
func SvcLogin(ctx context.Context, db *mongo.Database, req *gennoauth.LoginRequest) *gennoauth.LoginResponse {
	// Both stay nil if the client sent neither, login returns a problem for that
	var username *string
	var userCode *int
	switch public := req.GetPublic().(type) {
	case *gennoauth.LoginRequest_Username:
		username = &public.Username
	case *gennoauth.LoginRequest_UserCode:
		userCode = new(int(public.UserCode))
	}

	sessionToken, problems := login(config.GetServerConfig(), ctx, db, username, req.GetPassword(), req.GetDevice(), userCode)
	if problems != nil {
		return &gennoauth.LoginResponse{
			Result: &gennoauth.LoginResponse_Problems{Problems: problems},
		}
	}
	if sessionToken == "" {
		return &gennoauth.LoginResponse{
			Result: &gennoauth.LoginResponse_Problems{Problems: util.MakeServerErrorList()},
		}
	}
	return &gennoauth.LoginResponse{
		Result: &gennoauth.LoginResponse_SessionToken{SessionToken: sessionToken},
	}
}

func login(cfg *config.ServerConfig, ctx context.Context, db *mongo.Database, username *string, password, device string, userCode *int) (string, *genutil.ProblemList) {
	var dbUser *user.DBUser = nil
	var problem *genutil.Problem = nil
	var publicField genutil.Field
	var hrPublicField string

	// Login with username
	if username != nil && userCode == nil {
		publicField = genutil.Field_USERNAME
		hrPublicField = "username"
		dbUser, problem = repository.FindByUsername(ctx, db, user.NormalizeUsername(*username))
	}

	// Login with usercode
	if userCode != nil && username == nil {
		publicField = genutil.Field_USER_CODE
		hrPublicField = "user code"
		dbUser, problem = repository.FindByUserCode(ctx, db, *userCode)
	}

	// If both are missing
	if userCode == nil && username == nil {
		log.Error("Missing either a username or usercode, one is required")
		return "", makeMissingUsernameUsercodeProblemList()
	}

	// If both are present
	if userCode != nil && username != nil {
		log.Error("Both username and usercode were sent, but only one is accepted")
		return "", makeMissingUsernameUsercodeProblemList()
	}

	if problem != nil {
		log.Error("Unable to get user by %s: %v", hrPublicField, problem)
		return "", makeServerErrorProblemList()
	}

	// We need to waste time here so users can't tell if the user exists or not
	if dbUser == nil {
		util.WasteTime()
		return "", makeInvalidCredsProblemList(publicField, hrPublicField)
	}

	// Count the attempt before checking the password, see AddPasswordAttempt
	allowed, problem := repository.AddPasswordAttempt(ctx, db, dbUser.UUID)
	if problem != nil {
		return "", makeServerErrorProblemList()
	}
	if !allowed {
		log.Warn("User %s is locked out, too many wrong passwords", dbUser.Username)
		return "", makeLockedOutProblemList()
	}

	// Check that the password is right
	passwordIsRight := util.PasswordAndHashAreEqual(password, dbUser.HashedPassword)
	if !passwordIsRight {
		log.Error("Wrong password for user %s", dbUser.Username)
		return "", makeInvalidCredsProblemList(publicField, hrPublicField)
	}

	// Even if they can't log in for another reason, the password wasn't wrong
	if problem := repository.ResetPasswordAttempts(ctx, db, dbUser.UUID); problem != nil {
		return "", makeServerErrorProblemList()
	}

	// Check that the user has been approved by an admin
	if dbUser.State != genuser.State_ACTIVE {
		log.Error("User %s has not been approved by an admin, so is unable to login.", dbUser.Username)
		return "", makeNotActiveProblemList()
	}

	// Expired sessions count towards the limit, so remove them first
	problem = repository.ClearExpiredSessionsByUuid(ctx, db, dbUser.UUID)
	if problem != nil {
		log.Error("Unable to clear expired sessions of user %s: %v", dbUser.Username, problem)
		return "", makeServerErrorProblemList()
	}

	// Finally we can generate the session token and try to log the user in.
	// AddSession checks that the user is still active, has the same password, and
	// is below the session limit.
	sessionToken := util.MakeRandomString(cfg.SessionTokenLen)
	hashedToken := util.QuickInsecureHash(*sessionToken)

	session := user.BuildSession(cfg, device, *hashedToken)
	problem = repository.AddSession(ctx, db, dbUser.UUID, dbUser.HashedPassword, *session)
	if problem != nil {
		log.Error("Unable to login user %v: %v", dbUser.UUID, problem)
		return "", util.ProblemToProblemList(problem)
	}
	log.Info("User %s has logged in", dbUser.Username)
	return *sessionToken, nil
}

// GetUserFromSessionToken gets the user who is logged in with this session token.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - unhashedSessionToken: The session token sent by the client
//
// # Returns
//
//   - *user.DBUser: The logged in user. Nil if the session token isn't valid.
//   - user.Credential: The session, for AuthInfo and streams
//   - *genutil.Problem: Set if we couldn't check the token, which doesn't mean that it's invalid. Nil if there were no problems.
func GetUserFromSessionToken(ctx context.Context, db *mongo.Database, unhashedSessionToken string) (*user.DBUser, user.Credential, *genutil.Problem) {
	hashedToken := *util.QuickInsecureHash(unhashedSessionToken)
	dbUser, problem := repository.FindUserByHashedSessionToken(ctx, db, hashedToken)
	return dbUser, user.Credential{HashedSessionToken: hashedToken}, problem
}

func makeInvalidCredsProblemList(publicField genutil.Field, hrPublicField string) *genutil.ProblemList {
	uname := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new(publicField),
		Message:     "Invalid " + hrPublicField + " or password",
	}
	pass := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new(genutil.Field_PASSWORD),
		Message:     "Invalid " + hrPublicField + " or password",
	}

	list := make([]*genutil.Problem, 2)

	list[0] = &uname
	list[1] = &pass

	return &genutil.ProblemList{
		Problems: list,
	}
}

func makeMissingUsernameUsercodeProblemList() *genutil.ProblemList {
	uname := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new(genutil.Field_USERNAME),
		Message:     "Must enter username or user code, but not both",
	}
	pass := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new(genutil.Field_USER_CODE),
		Message:     "Must enter username or user code, but not both",
	}

	list := make([]*genutil.Problem, 2)

	list[0] = &uname
	list[1] = &pass

	return &genutil.ProblemList{
		Problems: list,
	}
}

func makeServerErrorProblemList() *genutil.ProblemList {
	serr := genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Unable to login because of a server error",
	}

	list := make([]*genutil.Problem, 1)

	list[0] = &serr

	return &genutil.ProblemList{
		Problems: list,
	}
}

func makeLockedOutProblemList() *genutil.ProblemList {
	return util.ProblemToProblemList(&genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "Too many wrong passwords. Ask an administrator to unlock your account.",
	})
}

func makeNotActiveProblemList() *genutil.ProblemList {
	serr := genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "This account has not been approved by an administrator yet.",
	}

	list := make([]*genutil.Problem, 1)

	list[0] = &serr

	return &genutil.ProblemList{
		Problems: list,
	}
}

// SvcGetThisSession gets the details of the session that made the request.
//
// # Parameters
//
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//
// # Returns
//
//   - *genauth.GetThisSessionResponse: Nil if the user doesn't have this session.
func SvcGetThisSession(dbUser *user.DBUser, hashedSessionToken string) *genauth.GetThisSessionResponse {
	session := dbUser.FindSession(hashedSessionToken)
	if session == nil {
		return nil
	}
	response := &genauth.GetThisSessionResponse{Session: session.ToProto()}
	response.Session.IsThisSession = true
	return response
}

// SvcLogoutHere logs a user out of the session that made the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//
// # Returns
//
//   - *genauth.LogoutHereResponse: Has a problem if the user wasn't logged out. Never nil.
func SvcLogoutHere(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, hashedSessionToken string) *genauth.LogoutHereResponse {
	// If the session is already gone the user is logged out, so that's fine
	_, problem := repository.RemoveSessionByHashedToken(ctx, db, userUUID, hashedSessionToken)
	return &genauth.LogoutHereResponse{Problem: problem}
}

// SvcLogoutSomewhere logs a user out of one of their own sessions.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who made the request
//   - req: Logout request from the client
//
// # Returns
//
//   - *genauth.LogoutSomewhereResponse: Has a problem if the session wasn't logged out. Never nil.
func SvcLogoutSomewhere(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, req *genauth.LogoutSomewhereRequest) *genauth.LogoutSomewhereResponse {
	sessionUUID, err := uuid.Parse(req.GetSessionUuid())
	if err != nil {
		return &genauth.LogoutSomewhereResponse{Problem: &genutil.Problem{
			ProblemType: genutil.ProblemType_INVALID_INPUT,
			Message:     "Must be a valid UUID",
			Field:       new(genutil.Field_SESSION_UUID),
		}}
	}

	removed, problem := repository.RemoveSessionByUUID(ctx, db, userUUID, sessionUUID)
	if problem == nil && !removed {
		problem = &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Session not found",
			Field:       new(genutil.Field_SESSION_UUID),
		}
	}
	return &genauth.LogoutSomewhereResponse{Problem: problem}
}

// SvcLogoutEverywhere logs a user out of all their sessions, including the one
// that made the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who made the request
//
// # Returns
//
//   - *genauth.LogoutEverywhereResponse: Has a problem if the user wasn't logged out. Never nil.
func SvcLogoutEverywhere(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) *genauth.LogoutEverywhereResponse {
	return &genauth.LogoutEverywhereResponse{Problem: repository.RemoveAllSessions(ctx, db, userUUID)}
}
