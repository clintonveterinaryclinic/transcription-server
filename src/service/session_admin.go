package service

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcWatchAllSessions sends the active sessions of everyone, grouped by user, and sends all
// of them again every time one changes. Removes the expired ones of everyone from the
// database every WatchSessionsPollingPeriodS. Ends the stream if the user is no longer an
// ADMIN, because the interceptor only checks that when it starts. Blocks until the stream
// ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The admin who made the request
//   - credential: What the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchAllSessions(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, send func(*genauth.WatchAllSessionsResponse) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go clearExpiredSessionsUntilDone(ctx, func(ctx context.Context) {
		repository.ClearExpiredSessions(ctx, db)
	})

	return watchWhileLoggedIn(ctx, db, dbUser, credential, send, func(ctx context.Context, current *user.DBUser) (*genauth.WatchAllSessionsResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.PermissionDenied, "Only admins can do this")
		}
		users, problem := repository.GetUsersWithSessions(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		return makeAllSessionsResponse(users, findSessionUUID(current, credential)), nil
	}, user.Collection)
}

// makeAllSessionsResponse converts the sessions of these users to a response, in the same
// order. Leaves out who only has expired ones.
func makeAllSessionsResponse(users []user.DBUser, this uuid.UUID) *genauth.WatchAllSessionsResponse {
	response := &genauth.WatchAllSessionsResponse{}
	for _, dbUser := range users {
		if sessions := makeSessions(dbUser.Sessions, this); len(sessions) > 0 {
			response.Users = append(response.Users, &genauth.UserSessions{
				UserUuid:  dbUser.UUID.String(),
				Username:  dbUser.Username,
				FirstName: dbUser.FirstName,
				LastName:  dbUser.LastName,
				Sessions:  sessions,
			})
		}
	}
	return response
}

// SvcLogoutSession ends one session of any user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *genauth.LogoutSessionResponse: Has a problem if the session wasn't ended. Never nil.
func SvcLogoutSession(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genauth.LogoutSessionRequest) *genauth.LogoutSessionResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem != nil {
		return &genauth.LogoutSessionResponse{Problem: problem}
	}
	// The same as when they do it themselves
	response := SvcLogoutSomewhere(ctx, db, userUUID, &genauth.LogoutSomewhereRequest{SessionUuid: req.GetSessionUuid()})
	if response.Problem == nil {
		log.Info("Admin %s ended session %s of user %s", admin.Username, req.GetSessionUuid(), userUUID)
	}
	return &genauth.LogoutSessionResponse{Problem: response.Problem}
}

// SvcLogoutUser ends all sessions of any user. Doesn't touch their API keys.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *genauth.LogoutUserResponse: Has a problem if they weren't ended. Never nil.
func SvcLogoutUser(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genauth.LogoutUserRequest) *genauth.LogoutUserResponse {
	userUUID, problem := parseUserUUID(req.GetUserUuid())
	if problem != nil {
		return &genauth.LogoutUserResponse{Problem: problem}
	}
	found, problem := repository.FindUserByUUID(ctx, db, userUUID)
	if problem == nil && found == nil {
		problem = &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
			Field:       new(genutil.Field_USER_UUID),
		}
	}
	if problem == nil {
		problem = repository.RemoveAllSessions(ctx, db, userUUID)
	}
	if problem == nil {
		log.Info("Admin %s ended all sessions of user %s", admin.Username, found.Username)
	}
	return &genauth.LogoutUserResponse{Problem: problem}
}
