package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
)

// Why a stream was stopped, see watchMyself
var errSessionExpired = errors.New("session expired")

// SvcWatchSessions sends the sessions of the user who made the request, and sends
// them again every time they change. Removes the expired ones from the database
// every WatchSessionsPollingPeriodS. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchSessions(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*genauth.GetSessionsResponse) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go clearExpiredSessionsUntilDone(ctx, db, dbUser.UUID)

	return watchMyself(ctx, db, dbUser, hashedSessionToken, send, func(current *user.DBUser) *genauth.GetSessionsResponse {
		return makeSessionsResponse(current.Sessions)
	})
}

// clearExpiredSessionsUntilDone removes the expired sessions of a user every
// WatchSessionsPollingPeriodS, until the context is canceled. Removing one changes
// the user, so everyone who is watching them gets a notification.
func clearExpiredSessionsUntilDone(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) {
	ticker := time.NewTicker(time.Duration(config.GetServerConfig().WatchSessionsPollingPeriodS) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Problems are already logged, and we try again next time. Not
			// canceled with the stream, that would be logged as a problem.
			repository.ClearExpiredSessionsByUuid(context.WithoutCancel(ctx), db, userUUID)
		}
	}
}

// makeSessionsResponse converts sessions to a response. The ones that expire first
// are at the top, and sorted by UUID if they expire at the same time.
func makeSessionsResponse(sessions []user.Session) *genauth.GetSessionsResponse {
	response := &genauth.GetSessionsResponse{}
	for _, session := range sessions {
		// It may have expired since they were last cleared
		if !session.IsExpired() {
			response.Sessions = append(response.Sessions, session.ToProto())
		}
	}
	slices.SortFunc(response.Sessions, func(a, b *genauth.Session) int {
		return cmp.Or(cmp.Compare(a.Expiration, b.Expiration), cmp.Compare(a.Uuid, b.Uuid))
	})
	return response
}

// SvcWatchMyDetails sends the details of the user who made the request, and sends
// them again every time they change. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchMyDetails(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*genuser.WatchMyDetailsResponse) error) error {
	return watchMyself(ctx, db, dbUser, hashedSessionToken, send, func(current *user.DBUser) *genuser.WatchMyDetailsResponse {
		return &genuser.WatchMyDetailsResponse{Details: current.ToProto()}
	})
}

// watchMyself sends a response made from the user who made the request, and sends
// it again every time it changes. The interceptor only checks the session when a
// stream starts, so this ends the stream as soon as the session does.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//   - makeResponse: Makes the response from the user as they are now
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func watchMyself[T proto.Message](ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(T) error, makeResponse func(*user.DBUser) T) error {
	notLoggedIn := status.Error(codes.Unauthenticated, "Not logged in")

	session := dbUser.FindSession(hashedSessionToken)
	if session == nil {
		return notLoggedIn
	}

	// Nothing changes in the database when a session expires, so use a timer
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(time.Until(time.Unix(session.Expiration, 0)), func() { cancel(errSessionExpired) })
	defer timer.Stop()

	var last T
	sent := false
	for current, problem := range repository.WatchUser(ctx, db, dbUser.UUID) {
		if problem != nil {
			return status.Error(codes.Unavailable, problem.GetMessage())
		}

		// They could have been logged out, disabled, or deleted
		if current == nil || current.State != genuser.State_ACTIVE {
			return notLoggedIn
		}
		if session := current.FindSession(hashedSessionToken); session == nil || session.IsExpired() {
			return notLoggedIn
		}

		// Something else about the user may have changed
		response := makeResponse(current)
		if sent && proto.Equal(last, response) {
			continue
		}
		if err := send(response); err != nil {
			return err
		}
		last, sent = response, true
	}

	if errors.Is(context.Cause(ctx), errSessionExpired) {
		return notLoggedIn
	}
	// The client is gone
	return status.FromContextError(ctx.Err()).Err()
}
