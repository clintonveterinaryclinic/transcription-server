package service

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// registerUser registers a user in the database, while checking that all the
// fields are valid. They are active right away.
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
//   - privileges: Required, nil is returned as a problem
//
// # Returns
//
//   - *user.DBUser: The new user. Nil if there were problems.
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was registered.
func registerUser(ctx context.Context, db *mongo.Database, inFirstName, inLastName, inUsername, inPassword string, inAlias *string, inUserCode *int, privileges *genuser.Privileges) (*user.DBUser, *genutil.ProblemList) {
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
		Privileges: privileges,
		UserCode:   inUserCode,
		State:      genuser.State_ACTIVE,
		Sessions:   []user.Session{}, // nil is stored as null, which sessions can't be added to
	}
	dbUser.UpdateSearchable()

	// Check that all the inputs are valid
	if problems := user.GetProblems(config.GetServerConfig(), &dbUser, password); problems != nil {
		return nil, problems
	}

	// Soft check for uniqueness, so we can report the username and user code at
	// once. The unique indexes still catch users registering at the same time.
	if problems := getUniquenessProblems(ctx, db, &dbUser); problems != nil {
		return nil, problems
	}

	hashedPassword, err := util.HashPassword(password)
	if err != nil {
		// Already logged by HashPassword
		return nil, &genutil.ProblemList{Problems: []*genutil.Problem{{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to register user. Try again later.",
		}}}
	}
	dbUser.HashedPassword = hashedPassword

	if problems := repository.RegisterUser(ctx, db, dbUser); problems != nil {
		return nil, problems
	}
	return &dbUser, nil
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

// SvcSearchForUser searches for users. Admins can find users in every state,
// everyone else only finds active users. Returns at most UserSearchMaxResults
// users.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request. The interceptor checks that they can search.
//   - req: Search request from the client. A blank query matches every user, see repository.SearchUsers.
//
// # Returns
//
//   - *genuser.SearchForUserResponse: Users that match the search. Nil if there was an error.
//   - error: gRPC error that is safe to send to the client. Unavailable if the database failed, and InvalidArgument if the query is too long.
func SvcSearchForUser(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genuser.SearchForUserRequest) (*genuser.SearchForUserResponse, error) {
	// Also the order of the results
	states := []genuser.State{genuser.State_ACTIVE}
	if dbUser.HasPrivileges(genuser.Privileges_ADMIN) {
		states = append(states,
			genuser.State_PENDING_APPROVAL,
			genuser.State_DISABLED,
			genuser.State_DELETED,
		)
	}

	cfg := config.GetServerConfig()
	if utf8.RuneCountInString(req.GetQuery()) > cfg.UserSearchMaxLen {
		return nil, status.Error(codes.InvalidArgument, "The search can be at most "+strconv.Itoa(cfg.UserSearchMaxLen)+" characters long")
	}
	found, problem := repository.SearchUsers(ctx, db, req.GetQuery(), cfg.UserSearchMaxResults, states)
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
//   - req: Update request from the client. A blank alias or LLM context removes it.
//
// # Returns
//
//   - *genuser.UpdateMyDetailsResponse: The user after the change, or all the problems that are safe to send to the client. Never nil.
func SvcUpdateMyDetails(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, req *genuser.UpdateMyDetailsRequest) *genuser.UpdateMyDetailsResponse {
	updated, problems := updateDetails(ctx, db, userUUID, user.DetailsUpdate{
		FirstName: req.FirstName, LastName: req.LastName, Alias: req.Alias, LLMContext: req.LlmContext,
	})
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
// are left as they are, and a blank alias or LLM context removes it.
//
// # Returns
//
//   - *user.DBUser: The user after the change. Nil if there were problems.
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was changed.
func updateDetails(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, update user.DetailsUpdate) (*user.DBUser, *genutil.ProblemList) {
	update = user.DetailsUpdate{
		FirstName:  trimOptional(update.FirstName),
		LastName:   trimOptional(update.LastName),
		Alias:      trimOptional(update.Alias),
		LLMContext: trimOptional(update.LLMContext),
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
