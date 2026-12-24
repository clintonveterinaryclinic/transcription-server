package service

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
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
	var publicField string
	var hrPublicField string

	// Login with username
	if username != nil && userCode == nil {
		publicField = "username"
		hrPublicField = "username"
		dbUser, problem = repository.FindByUsername(ctx, db, user.NormalizeUsername(*username))
	}

	// Login with usercode
	if userCode != nil && username == nil {
		publicField = "user_code"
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

	// Check that the password is right
	passwordIsRight := util.PasswordAndHashAreEqual(password, dbUser.HashedPassword)
	if !passwordIsRight {
		log.Error("Wrong password for user %s", dbUser.Username)
		return "", makeInvalidCredsProblemList(publicField, hrPublicField)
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
	// AddSession checks that the user is active and below the session limit.
	sessionToken := util.MakeRandomString(cfg.SessionTokenLen)
	hashedToken := util.QuickInsecureHash(*sessionToken)

	session := user.BuildSession(cfg, device, *hashedToken)
	problem = repository.AddSession(ctx, db, dbUser.UUID, *session)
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
//   - *genutil.Problem: Set if we couldn't check the token, which doesn't mean that it's invalid. Nil if there were no problems.
func GetUserFromSessionToken(ctx context.Context, db *mongo.Database, unhashedSessionToken string) (*user.DBUser, *genutil.Problem) {
	hashedToken := util.QuickInsecureHash(unhashedSessionToken)
	return repository.FindUserByHashedSessionToken(ctx, db, *hashedToken)
}

func makeInvalidCredsProblemList(publicField, hrPublicField string) *genutil.ProblemList {
	uname := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new(publicField),
		Message:     "Invalid " + hrPublicField + " or password",
	}
	pass := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new("password"),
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
		Field:       new("username"),
		Message:     "Must enter username or user code, but not both",
	}
	pass := genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Field:       new("user_code"),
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
