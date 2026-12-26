package service

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcRegisterUser adds a new user, who can log in right away.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.RegisterUserResponse: Never nil. Problems are safe to send to the client.
func SvcRegisterUser(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.RegisterUserRequest) *genuser.RegisterUserResponse {
	var userCode *int
	if req.UserCode != nil {
		userCode = new(int(req.GetUserCode()))
	}

	registered, problems := registerUser(ctx, db, req.GetFirstName(), req.GetLastName(), req.GetUsername(), req.GetPassword(), req.Alias, userCode, req.Privileges)
	if problems != nil {
		return &genuser.RegisterUserResponse{Result: &genuser.RegisterUserResponse_Problems{Problems: problems}}
	}
	log.Info("Admin %s registered user %s as %s", admin.Username, registered.Username, req.GetPrivileges())
	return &genuser.RegisterUserResponse{Result: &genuser.RegisterUserResponse_User{User: registered.ToProto()}}
}

// MakeFirstAdmin makes the admin from the config, if there are no admins at all.
// Only admins can register users, so otherwise nobody could ever log in. Does
// nothing if the config doesn't have one.
//
// # Parameters
//
//   - ctx:
//   - db: DB Client
//   - cfg:
//
// # Returns
//
//   - *genutil.ProblemList: Why the admin wasn't made. Nil if there is one now, or if the config doesn't have one.
func MakeFirstAdmin(ctx context.Context, db *mongo.Database, cfg *config.ServerConfig) *genutil.ProblemList {
	exists, problem := repository.AdminExists(ctx, db)
	if problem != nil {
		return util.ProblemToProblemList(problem)
	}
	if exists {
		return nil
	}
	if cfg.FirstAdminUsername == "" {
		log.Warn("There are no admins, so nobody can add users. Set FIRST_ADMIN_USERNAME and FIRST_ADMIN_PASSWORD to make one.")
		return nil
	}

	admin, problems := registerUser(ctx, db, "First", "Admin", cfg.FirstAdminUsername, cfg.FirstAdminPassword, nil, nil, new(genuser.Privileges_ADMIN))
	if problems != nil {
		// Another server that started at the same time may have just made them
		if exists, problem := repository.AdminExists(ctx, db); problem == nil && exists {
			return nil
		}
		return problems
	}
	log.Info("Made the first admin, %s", admin.Username)
	return nil
}

// SvcUpdateUser changes the details of a user. Only changes the fields that are in
// the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.UpdateUserResponse: Never nil. Problems are safe to send to the client.
func SvcUpdateUser(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.UpdateUserRequest) *genuser.UpdateUserResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem != nil {
		return &genuser.UpdateUserResponse{Result: &genuser.UpdateUserResponse_Problems{Problems: makeUserProblemList(problem)}}
	}

	updated, problems := updateDetails(ctx, db, userUUID, user.DetailsUpdate{FirstName: req.FirstName, LastName: req.LastName, Alias: req.Alias})
	if problems != nil {
		return &genuser.UpdateUserResponse{Result: &genuser.UpdateUserResponse_Problems{Problems: addUserUUIDField(problems)}}
	}
	log.Info("Admin %s updated the details of user %s", admin.Username, updated.Username)
	return &genuser.UpdateUserResponse{Result: &genuser.UpdateUserResponse_User{User: updated.ToProto()}}
}

// SvcChangeUserPassword changes the password of a user and logs them out
// everywhere. The password of an admin can't be changed, not even their own.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.ChangeUserPasswordResponse: Never nil. Problems are safe to send to the client.
func SvcChangeUserPassword(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.ChangeUserPasswordRequest) *genuser.ChangeUserPasswordResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem == nil {
		problem = util.GetPasswordProblem(config.GetServerConfig(), req.GetPassword())
	}
	if problem != nil {
		return &genuser.ChangeUserPasswordResponse{Problems: makeUserProblemList(problem)}
	}

	hashedPassword, err := util.HashPassword(req.GetPassword())
	if err != nil {
		// Already logged by HashPassword
		return &genuser.ChangeUserPasswordResponse{Problems: util.ProblemToProblemList(&genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to change the password. Try again later.",
		})}
	}

	if problem := repository.ChangeUserPassword(ctx, db, userUUID, hashedPassword); problem != nil {
		return &genuser.ChangeUserPasswordResponse{Problems: makeUserProblemList(problem)}
	}
	log.Info("Admin %s changed the password of user %s", admin.Username, userUUID)
	return &genuser.ChangeUserPasswordResponse{}
}

// SvcResetPasswordAttempts unlocks a user who used the wrong password too many
// times. Also works on admins.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.ResetPasswordAttemptsResponse: Never nil. Problems are safe to send to the client.
func SvcResetPasswordAttempts(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.ResetPasswordAttemptsRequest) *genuser.ResetPasswordAttemptsResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem == nil {
		problem = repository.ResetPasswordAttempts(ctx, db, userUUID)
	}
	if problem != nil {
		return &genuser.ResetPasswordAttemptsResponse{Problems: makeUserProblemList(problem)}
	}
	log.Info("Admin %s reset the password attempts of user %s", admin.Username, userUUID)
	return &genuser.ResetPasswordAttemptsResponse{}
}

// SvcUpdateUserState approves, disables, or deletes a user, and logs them out
// everywhere. Users who aren't active can't log in. Admins can only be active or
// disabled.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.UpdateUserStateResponse: Never nil. Problems are safe to send to the client.
func SvcUpdateUserState(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.UpdateUserStateRequest) *genuser.UpdateUserStateResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem != nil {
		return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_Problems{Problems: makeUserProblemList(problem)}}
	}
	// Clients can also send numbers that aren't in the enum
	if _, known := genuser.State_name[int32(req.GetState())]; req.State == nil || !known {
		return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_Problems{Problems: util.ProblemToProblemList(makeInvalidFieldProblem(genutil.Field_STATE, "Must be a valid state"))}}
	}

	current, problem := repository.FindUserByUUID(ctx, db, userUUID)
	if problem == nil && current == nil {
		problem = &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
		}
	}
	if problem != nil {
		return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_Problems{Problems: makeUserProblemList(problem)}}
	}
	if current.State == req.GetState() {
		// Nothing to change, so don't log them out
		return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_User{User: current.ToProto()}}
	}

	updated, problem := repository.UpdateUserState(ctx, db, userUUID, current.State, req.GetState())
	if problem != nil {
		return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_Problems{Problems: makeUserProblemList(problem)}}
	}
	log.Info("Admin %s changed the state of user %s from %s to %s", admin.Username, updated.Username, current.State, req.GetState())
	return &genuser.UpdateUserStateResponse{Result: &genuser.UpdateUserStateResponse_User{User: updated.ToProto()}}
}

// SvcUpdateUserPermissions changes the privileges of a user. The privileges of an
// admin can't be lowered, not even their own.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genuser.UpdateUserPermissionsResponse: Never nil. Problems are safe to send to the client.
func SvcUpdateUserPermissions(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genuser.UpdateUserPermissionsRequest) *genuser.UpdateUserPermissionsResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem != nil {
		return &genuser.UpdateUserPermissionsResponse{Result: &genuser.UpdateUserPermissionsResponse_Problems{Problems: makeUserProblemList(problem)}}
	}
	// Clients can also send numbers that aren't in the enum
	if _, known := genuser.Privileges_name[int32(req.GetPrivileges())]; req.Privileges == nil || !known {
		return &genuser.UpdateUserPermissionsResponse{Result: &genuser.UpdateUserPermissionsResponse_Problems{Problems: util.ProblemToProblemList(makeInvalidFieldProblem(genutil.Field_PRIVILEGES, "Must be valid privileges"))}}
	}

	updated, problem := repository.UpdateUserPrivileges(ctx, db, userUUID, req.GetPrivileges())
	if problem != nil {
		return &genuser.UpdateUserPermissionsResponse{Result: &genuser.UpdateUserPermissionsResponse_Problems{Problems: makeUserProblemList(problem)}}
	}
	log.Info("Admin %s changed the privileges of user %s to %s", admin.Username, updated.Username, req.GetPrivileges())
	return &genuser.UpdateUserPermissionsResponse{Result: &genuser.UpdateUserPermissionsResponse_User{User: updated.ToProto()}}
}

// makeUserProblemList makes a list from a problem with the user in the user_uuid
// field of a request, see addUserUUIDField.
func makeUserProblemList(problem *genutil.Problem) *genutil.ProblemList {
	return addUserUUIDField(util.ProblemToProblemList(problem))
}

// addUserUUIDField sets the field to USER_UUID if the user wasn't found. The
// repository doesn't, because it doesn't know if the UUID came from the request.
func addUserUUIDField(problems *genutil.ProblemList) *genutil.ProblemList {
	for _, problem := range problems.GetProblems() {
		if problem.GetProblemType() == genutil.ProblemType_NOT_FOUND && problem.Field == nil {
			problem.Field = new(genutil.Field_USER_UUID)
		}
	}
	return problems
}

// parseUserUUID parses the user_uuid field of a request. The problem is nil if it
// is valid.
func parseUserUUID(str string) (uuid.UUID, *genutil.Problem) {
	return parseUUID(genutil.Field_USER_UUID, str)
}

// parseUUID parses a field of a request. The problem is nil if it is valid.
func parseUUID(field genutil.Field, str string) (uuid.UUID, *genutil.Problem) {
	parsed, err := uuid.Parse(str)
	if err != nil {
		return uuid.Nil, makeInvalidFieldProblem(field, "Must be a valid UUID")
	}
	return parsed, nil
}

func makeInvalidFieldProblem(field genutil.Field, message string) *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Message:     message,
		Field:       new(field),
	}
}
