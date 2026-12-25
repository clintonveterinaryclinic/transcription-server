package service

import (
	"context"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcRegisterUser registers the user in the request, see registerUser.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Register request from the client
//
// # Returns
//
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was registered.
func SvcRegisterUser(ctx context.Context, db *mongo.Database, req *gennoauth.RegisterRequest) *genutil.ProblemList {
	var userCode *int
	if req.UserCode != nil {
		userCode = new(int(req.GetUserCode()))
	}

	return registerUser(ctx, db, req.GetFirstName(), req.GetLastName(), req.GetUsername(), req.GetPassword(), req.Alias, userCode)
}

// Registers a user in the database, while checking that all the fields are valid.
// The user can't do anything until they are approved: they start as
// PENDING_APPROVAL without any privileges.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - inFirstName: First name of the user
//   - inLastName: Last name of the user
//   - inUsername: Username of the user, doesn't have to be normalized
//   - inPassword: Plain password of the user
//   - inAlias: Optional alias of the user
//   - inUserCode: Optional user code of the user
//
// # Returns
//
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was registered.
func registerUser(ctx context.Context, db *mongo.Database, inFirstName, inLastName, inUsername, inPassword string, inAlias *string, inUserCode *int) *genutil.ProblemList {
	// Trim the inputs
	firstName := strings.TrimSpace(inFirstName)
	lastName := strings.TrimSpace(inLastName)
	username := user.NormalizeUsername(inUsername) // also trims
	password := inPassword                         // not trimmed, GetProblems rejects spaces
	var alias *string
	if inAlias != nil {
		// A blank alias is the same as no alias
		if trimmed := strings.TrimSpace(*inAlias); trimmed != "" {
			alias = &trimmed
		}
	}

	// HashedPassword is set later, hashing is slow so only do it for valid users
	dbUser := user.DBUser{
		UUID:       uuid.New(),
		Username:   username,
		FirstName:  firstName,
		LastName:   lastName,
		Alias:      alias,
		Privileges: nil,
		UserCode:   inUserCode,
		State:      genuser.State_PENDING_APPROVAL,
		Sessions:   []user.Session{}, // nil is stored as null, which sessions can't be added to
	}
	dbUser.UpdateSearchable()

	// Check that all the inputs are valid
	if problems := user.GetProblems(config.GetServerConfig(), &dbUser, password); problems != nil {
		return problems
	}

	// Soft check for uniqueness, so we can report the username and user code at
	// once. The unique indexes still catch users registering at the same time.
	if problems := getUniquenessProblems(ctx, db, &dbUser); problems != nil {
		return problems
	}

	hashedPassword, err := util.HashPassword(password)
	if err != nil {
		// Already logged by HashPassword
		return &genutil.ProblemList{Problems: []*genutil.Problem{{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to register user. Try again later.",
		}}}
	}
	dbUser.HashedPassword = hashedPassword

	return repository.RegisterUser(ctx, db, dbUser)
}

// getUniquenessProblems checks if the username or user code belong to another user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user we want to save
//
// # Returns
//
//   - *genutil.ProblemList: A problem for every field that is taken, or only the server error if the database failed. Nil if there were no problems.
func getUniquenessProblems(ctx context.Context, db *mongo.Database, dbUser *user.DBUser) *genutil.ProblemList {
	problems := genutil.ProblemList{}

	existing, problem := repository.FindByUsername(ctx, db, dbUser.Username)
	if problem != nil {
		return &genutil.ProblemList{Problems: []*genutil.Problem{problem}}
	}
	if existing != nil {
		problems.Problems = append(problems.Problems, &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "Username is already taken",
			Field:       new(genutil.Field_USERNAME),
		})
	}

	if dbUser.UserCode != nil {
		existing, problem := repository.FindByUserCode(ctx, db, *dbUser.UserCode)
		if problem != nil {
			return &genutil.ProblemList{Problems: []*genutil.Problem{problem}}
		}
		if existing != nil {
			problems.Problems = append(problems.Problems, &genutil.Problem{
				ProblemType: genutil.ProblemType_UNAVAILABLE,
				Message:     "User code is already taken",
				Field:       new(genutil.Field_USER_CODE),
			})
		}
	}

	if len(problems.Problems) == 0 {
		return nil
	}
	return &problems
}

// SvcSearchForUser searches for users. Needs at least STAFF privileges. Admins
// can find users in every state, everyone else only finds active users. Returns
// at most UserSearchMaxResults users.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - req: Search request from the client. A blank query matches every user, see repository.SearchUsers.
//
// # Returns
//
//   - *genuser.SearchForUserResponse: Users that match the search. Nil if there was an error.
//   - error: gRPC error that is safe to send to the client. PermissionDenied if the user isn't allowed to search.
func SvcSearchForUser(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genuser.SearchForUserRequest) (*genuser.SearchForUserResponse, error) {
	if !dbUser.HasPrivileges(genuser.Privileges_STAFF) {
		log.Warn("User %s isn't allowed to search for users", dbUser.Username)
		return nil, status.Error(codes.PermissionDenied, "You are not allowed to search for users")
	}

	// Also the order of the results
	states := []genuser.State{genuser.State_ACTIVE}
	if dbUser.HasPrivileges(genuser.Privileges_ADMIN) {
		states = append(states,
			genuser.State_PENDING_APPROVAL,
			genuser.State_DISABLED,
			genuser.State_DELETED,
		)
	}

	found, problem := repository.SearchUsers(ctx, db, req.GetQuery(), config.GetServerConfig().UserSearchMaxResults, states)
	if problem != nil {
		return nil, status.Error(codes.Unavailable, problem.GetMessage())
	}

	response := &genuser.SearchForUserResponse{}
	for _, match := range found {
		response.Users = append(response.Users, match.ToProto())
	}
	return response, nil
}

// SvcUpdateMyDetails changes the details of the user who made the request. Only
// changes the fields that are in the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who made the request
//   - req: Update request from the client. A blank alias removes it.
//
// # Returns
//
//   - *genuser.UpdateMyDetailsResponse: The user after the change, or all the problems that are safe to send to the client. Never nil.
func SvcUpdateMyDetails(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, req *genuser.UpdateMyDetailsRequest) *genuser.UpdateMyDetailsResponse {
	updated, problems := updateDetails(ctx, db, userUUID, req.FirstName, req.LastName, req.Alias)
	if problems != nil {
		return &genuser.UpdateMyDetailsResponse{
			Result: &genuser.UpdateMyDetailsResponse_Problems{Problems: problems},
		}
	}
	return &genuser.UpdateMyDetailsResponse{
		Result: &genuser.UpdateMyDetailsResponse_User{User: updated.ToProto()},
	}
}

// updateDetails validates and saves the details of a user. Fields that are nil
// are left as they are, and a blank alias removes it.
//
// # Returns
//
//   - *user.DBUser: The user after the change. Nil if there were problems.
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was changed.
func updateDetails(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, firstName, lastName, alias *string) (*user.DBUser, *genutil.ProblemList) {
	update := user.DetailsUpdate{
		FirstName: trimOptional(firstName),
		LastName:  trimOptional(lastName),
		Alias:     trimOptional(alias),
	}
	if problems := update.GetProblems(config.GetServerConfig()); problems != nil {
		return nil, problems
	}

	updated, problem := repository.UpdateUserDetails(ctx, db, userUUID, update)
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	return updated, nil
}

// trimOptional trims the spaces from a string, or returns nil if there is none
func trimOptional(str *string) *string {
	if str == nil {
		return nil
	}
	return new(strings.TrimSpace(*str))
}
