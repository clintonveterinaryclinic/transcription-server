package service

import (
	"context"
	"sync"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// How many pieces of audio can wait for a client that is too slow, before the oldest
// is dropped. They are about 40 ms each, and never more than 100 ms.
const maxWaitingChunks = 10

// How long a client can take to accept a piece of audio. One that lost its connection
// looks the same as a slow one, and the microphone would stay on for it. Shorter in
// the tests.
var slowClientTimeout = 30 * time.Second

// SvcStreamAudio lets an admin listen to a microphone. The microphone server only
// streams while this is running. Ends the stream when the session ends, the user is no
// longer an admin, or the microphone server is deleted or gets another URL. Blocks
// until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - req: Request from the client
//   - send: Sends a response to the client. Can still be busy after this returns if the client is slow, gRPC stops it when the stream ends.
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcStreamAudio(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, req *genmicrophone.StreamAudioRequest, send func(*genmicrophone.StreamAudioResponse) error) error {
	serverUUID, problem := parseUUID(genutil.Field_MICROPHONE_SERVER_UUID, req.GetMicrophoneServerUuid())
	if problem != nil {
		return status.Error(codes.InvalidArgument, "The UUID of the microphone server isn't valid")
	}
	microphoneUUID, problem := parseUUID(genutil.Field_MICROPHONE_UUID, req.GetMicrophoneUuid())
	if problem != nil {
		return status.Error(codes.InvalidArgument, "The UUID of the microphone isn't valid")
	}

	// Whatever ends first stops the rest, and is the reason the client gets
	listenCtx, stop := context.WithCancelCause(ctx)
	var listening sync.WaitGroup
	// Nil until we listen
	var server *genmicrophone.MicrophoneServer

	// This checks everything before it sends for the first time, so only listen after
	// that. It's already watching for changes by then, so it can't miss a logout.
	stop(watchWhileLoggedIn(listenCtx, db, dbUser, hashedSessionToken, func(current *genmicrophone.MicrophoneServer) error {
		// Sent again when something else changes, like its name or microphones
		if server == nil {
			server = current
			listening.Go(func() { passOnAudio(listenCtx, stop, dbUser, current, microphoneUUID, send) })
		}
		return nil
	}, func(ctx context.Context, current *user.DBUser) (*genmicrophone.MicrophoneServer, error) {
		if !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.PermissionDenied, "Only admins can do this")
		}
		found, problem := repository.FindMicrophoneServerByUUID(ctx, db, serverUUID)
		switch {
		case problem != nil:
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		case found == nil && server == nil:
			return nil, status.Error(codes.NotFound, "Microphone server not found")
		case found == nil:
			return nil, status.Error(codes.NotFound, "The microphone server was deleted")
		case server != nil && found.URL != server.Url:
			return nil, status.Error(codes.Unavailable, "The URL of the microphone server was changed. Start listening again.")
		}
		return found.ToProto(), nil
	}, microphone.Collection))
	// The connection to the microphone server is always closed when this returns
	listening.Wait()

	if ctx.Err() != nil {
		// The client is gone
		return status.FromContextError(ctx.Err()).Err()
	}
	return context.Cause(listenCtx)
}

// passOnAudio listens to a microphone, and sends the audio to the client. A client that
// is too slow loses the oldest audio, so it never gets a delay that keeps growing.
// Blocks until the connection to the microphone server is closed.
//
// # Parameters
//
//   - ctx: Cancel it to stop listening
//   - stop: Cancels ctx, with the reason as a status that is safe to send to the client
//   - dbUser: The user who listens, for the logs
//   - server: The microphone server
//   - microphoneUUID:
//   - send: Sends a response to the client
func passOnAudio(ctx context.Context, stop context.CancelCauseFunc, dbUser *user.DBUser, server *genmicrophone.MicrophoneServer, microphoneUUID uuid.UUID, send func(*genmicrophone.StreamAudioResponse) error) {
	// Rooms are private, so it has to be possible to look up who listened
	log.Info("Admin %s started listening to microphone %s of %s at %s", dbUser.Username, microphoneUUID, server.Name, server.Url)
	started := time.Now()
	defer func() {
		log.Info("Admin %s stopped listening to microphone %s of %s at %s after %s: %v", dbUser.Username, microphoneUUID, server.Name, server.Url,
			time.Since(started).Round(time.Second), context.Cause(ctx))
	}()

	waiting := make(chan *genmicrophone.AudioChunk, maxWaitingChunks)
	// Not waited for, because send only stops blocking when the stream ends
	go sendWaitingAudio(ctx, stop, waiting, send)

	stop(microphoneclient.StreamAudio(ctx, server.Url, microphoneUUID, func(chunk *genmicrophone.AudioChunk) {
		for {
			select {
			case waiting <- chunk:
				return
			default:
			}
			// Full, so drop the oldest. It may have been sent in the meantime.
			select {
			case <-waiting:
			default:
			}
		}
	}))
}

// sendWaitingAudio sends the audio that is waiting to the client, until the context is
// canceled. Cancels it itself when the client is gone or much too slow.
func sendWaitingAudio(ctx context.Context, stop context.CancelCauseFunc, waiting <-chan *genmicrophone.AudioChunk, send func(*genmicrophone.StreamAudioResponse) error) {
	for {
		select {
		case <-ctx.Done():
			return
		case chunk := <-waiting:
			// Both can be ready, and nothing is sent after the end
			if ctx.Err() != nil {
				return
			}
			tooSlow := time.AfterFunc(slowClientTimeout, func() {
				stop(status.Error(codes.Unavailable, "Your connection is too slow to listen. Try again later."))
			})
			err := send(&genmicrophone.StreamAudioResponse{Chunk: chunk})
			tooSlow.Stop()
			if err != nil {
				stop(err)
				return
			}
		}
	}
}
