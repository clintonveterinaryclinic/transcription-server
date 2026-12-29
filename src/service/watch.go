package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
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

// Why a stream was stopped, see watchWhileLoggedIn
var errCredentialExpired = errors.New("session or API key expired")

// SvcWatchSessions sends the sessions of the user who made the request, and sends
// them again every time they change. Removes the expired ones from the database
// every WatchSessionsPollingPeriodS. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - credential: What the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchSessions(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, send func(*genauth.GetSessionsResponse) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go clearExpiredSessionsUntilDone(ctx, func(ctx context.Context) {
		repository.ClearExpiredSessionsByUuid(ctx, db, dbUser.UUID)
	})

	return watchWhileLoggedIn(ctx, db, dbUser, credential, send, func(_ context.Context, current *user.DBUser) (*genauth.GetSessionsResponse, error) {
		return &genauth.GetSessionsResponse{Sessions: makeSessions(current.Sessions, findSessionUUID(current, credential))}, nil
	})
}

// clearExpiredSessionsUntilDone removes expired sessions every
// WatchSessionsPollingPeriodS, until the context is canceled. Removing one changes
// the user, so everyone who is watching them gets a notification.
func clearExpiredSessionsUntilDone(ctx context.Context, clear func(context.Context)) {
	ticker := time.NewTicker(time.Duration(config.GetServerConfig().WatchSessionsPollingPeriodS) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Problems are already logged, and we try again next time. Not
			// canceled with the stream, that would be logged as a problem.
			clear(context.WithoutCancel(ctx))
		}
	}
}

// makeSessions converts the sessions that aren't expired to what we send to clients. The
// ones that expire first are at the top, and sorted by UUID if they expire at the same time.
//
// # Parameters
//
//   - sessions:
//   - this: The one that the request was made with, see findSessionUUID
//
// # Returns
//
//   - []*genauth.Session:
func makeSessions(sessions []user.Session, this uuid.UUID) []*genauth.Session {
	var converted []*genauth.Session
	for _, session := range sessions {
		// It may have expired since they were last cleared
		if !session.IsExpired() {
			current := session.ToProto()
			current.IsThisSession = session.UUID == this
			converted = append(converted, current)
		}
	}
	slices.SortFunc(converted, func(a, b *genauth.Session) int {
		return cmp.Or(cmp.Compare(a.Expiration, b.Expiration), cmp.Compare(a.Uuid, b.Uuid))
	})
	return converted
}

// findSessionUUID is the UUID of the session that a request was made with. uuid.Nil if it
// was made with an API key.
func findSessionUUID(dbUser *user.DBUser, credential user.Credential) uuid.UUID {
	if credential.IsSession() {
		if session := dbUser.FindSession(credential.HashedSessionToken); session != nil {
			return session.UUID
		}
	}
	return uuid.Nil
}

// SvcWatchMyDetails sends the details of the user who made the request, and sends
// them again every time they change. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - credential: What the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchMyDetails(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, send func(*genuser.WatchMyDetailsResponse) error) error {
	return watchWhileLoggedIn(ctx, db, dbUser, credential, send, func(_ context.Context, current *user.DBUser) (*genuser.WatchMyDetailsResponse, error) {
		return &genuser.WatchMyDetailsResponse{Details: current.ToProto(), LlmContext: current.LLMContext}, nil
	})
}

// watchWhileLoggedIn sends a response, and sends it again every time it changes.
// The interceptor only checks the session or API key when a stream starts, so this ends
// the stream as soon as it can't be used anymore.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - credential: What the request was made with
//   - send: Sends a response to the client
//   - makeResponse: Makes the response, and gets the user as they are now. An error ends the stream, so it has to be safe to send to the client.
//   - others: The collections the response is made from, if it's not only the user
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func watchWhileLoggedIn[T proto.Message](ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, send func(T) error, makeResponse func(context.Context, *user.DBUser) (T, error), others ...string) error {
	notLoggedIn := status.Error(codes.Unauthenticated, "Not logged in")

	valid, expiration := dbUser.CheckCredential(credential)
	if !valid {
		return notLoggedIn
	}

	// Nothing changes in the database when a session or API key expires, so use a timer
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if expiration != nil {
		timer := time.AfterFunc(time.Until(time.Unix(*expiration, 0)), func() { cancel(errCredentialExpired) })
		defer timer.Stop()
	}

	var last T
	sent := false
	for current, problem := range repository.WatchUser(ctx, db, dbUser.UUID, others...) {
		if problem != nil {
			return status.Error(codes.Unavailable, problem.GetMessage())
		}

		// They could have been logged out, disabled, or deleted, or the API key paused or
		// deleted
		if current == nil || current.State != genuser.State_ACTIVE {
			return notLoggedIn
		}
		if valid, _ := current.CheckCredential(credential); !valid {
			return notLoggedIn
		}

		response, err := makeResponse(ctx, current)
		if ctx.Err() != nil {
			// Not a problem with the response, see below
			break
		}
		if err != nil {
			return err
		}
		// Something else may have changed
		if sent && proto.Equal(last, response) {
			continue
		}
		if err := send(response); err != nil {
			return err
		}
		last, sent = response, true
	}

	if errors.Is(context.Cause(ctx), errCredentialExpired) {
		return notLoggedIn
	}
	// The client is gone
	return status.FromContextError(ctx.Err()).Err()
}

// watchText sends something with text that is added to, and sends what is new every time
// that it changes. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - credential: What the request was made with
//   - collection: What it's in
//   - find: Gets it as it is now, without its text. Also checks that the user can still see it. An error ends the stream, so it has to be safe to send to the client.
//   - sendNew: Sends it, and the text after what was already sent. Gets how many chunks that is. Returns how many it sent, and what is closed when there is a new draft. Never called more than once at a time.
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func watchText[T proto.Message](ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, collection string, find func(context.Context, *user.DBUser) (T, error), sendNew func(ctx context.Context, current T, sent int) (int, <-chan struct{}, error)) error {
	// Whatever ends first stops the rest, and is the reason the client gets
	watchCtx, stop := context.WithCancelCause(ctx)
	var sending sync.WaitGroup
	// Has the newest one that wasn't sent yet
	states := make(chan T, 1)
	sendAll := func() error {
		current := <-states
		for sent := 0; ; {
			added, changed, err := sendNew(watchCtx, current, sent)
			if watchCtx.Err() != nil {
				return status.FromContextError(watchCtx.Err()).Err()
			}
			if err != nil {
				return err
			}
			sent += added

			select {
			case <-watchCtx.Done():
				return status.FromContextError(watchCtx.Err()).Err()
			case current = <-states:
			case <-changed:
			}
		}
	}

	started := false
	stop(watchWhileLoggedIn(watchCtx, db, dbUser, credential, func(current T) error {
		select {
		case <-states:
		default:
		}
		states <- current
		// It checks everything before the first time, so only send the text after that
		if !started {
			started = true
			sending.Go(func() { stop(sendAll()) })
		}
		return nil
	}, find, collection))
	sending.Wait()

	if ctx.Err() != nil {
		// The client is gone
		return status.FromContextError(ctx.Err()).Err()
	}
	return context.Cause(watchCtx)
}
