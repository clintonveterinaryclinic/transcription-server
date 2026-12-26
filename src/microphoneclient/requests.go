package microphoneclient

import (
	"context"
	"errors"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
)

// How long a microphone server can take to answer, and how long it can be quiet while
// it streams audio. It also sends audio when nobody is talking, so if it doesn't, then
// something is wrong. Shorter in the tests.
var answerTimeout = 5 * time.Second

// Why a request was stopped, see answerTimeout
var errNoAnswer = errors.New("the microphone server didn't answer in time")

// StreamAudio listens to a microphone. Blocks until that ends, and the connection is
// closed by then.
//
// # Parameters
//
//   - ctx: Cancel it to stop listening
//   - url: URL of the microphone server
//   - microphoneUUID:
//   - receive: Gets every piece of audio, in order. Has to be fast, because it holds up the next one.
//
// # Returns
//
//   - error: Why it ended, as a status that is safe to send to the client. Never nil.
func StreamAudio(ctx context.Context, url string, microphoneUUID uuid.UUID, receive func(*genmicrophone.AudioChunk)) error {
	conn, err := Dial(url)
	if err != nil {
		return makeSafe(ctx, url, err)
	}
	defer conn.Close()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(answerTimeout, func() { cancel(errNoAnswer) })
	defer timer.Stop()

	stream, err := genbackend.NewMicrophoneBackendClient(conn).StreamAudio(ctx, &genbackend.StreamAudioRequest{MicrophoneUuid: microphoneUUID.String()})
	if err != nil {
		return makeSafe(ctx, url, err)
	}
	for {
		response, err := stream.Recv()
		if err != nil {
			// It was online, so it's probably about the microphone
			if status.Code(err) == codes.Unavailable && ctx.Err() == nil {
				log.Warn("The microphone server at %s stopped streaming audio: %v", url, err)
				return status.Error(codes.Unavailable, "The microphone can't be used right now. It may be unplugged, or its server went offline.")
			}
			return makeSafe(ctx, url, err)
		}
		timer.Reset(answerTimeout)
		receive(response.GetChunk())
	}
}

// UpdateMicrophoneSettings changes the settings of a microphone.
//
// # Parameters
//
//   - ctx: Context of the request
//   - url: URL of the microphone server
//   - req: Only the fields that are set are changed
//
// # Returns
//
//   - *genbackend.UpdateMicrophoneSettingsResponse: Its problems are safe to send to the client. Nil if there was an error.
//   - error: Why it couldn't be asked, as a status that is safe to send to the client
func UpdateMicrophoneSettings(ctx context.Context, url string, req *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
	conn, err := Dial(url)
	if err != nil {
		return nil, makeSafe(ctx, url, err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeoutCause(ctx, answerTimeout, errNoAnswer)
	defer cancel()
	response, err := genbackend.NewMicrophoneBackendClient(conn).UpdateMicrophoneSettings(ctx, req)
	if err != nil {
		return nil, makeSafe(ctx, url, err)
	}
	return response, nil
}

// makeSafe makes the status that clients get when a request to a microphone server
// fails. The real error is only logged, because it can have things like addresses in it.
//
// # Parameters
//
//   - ctx: The one the request was made with
//   - url: URL of the microphone server
//   - err: What went wrong
//
// # Returns
//
//   - error: Never nil
func makeSafe(ctx context.Context, url string, err error) error {
	// The microphone server also knows the deadline, and can be just before us
	noAnswer := errors.Is(context.Cause(ctx), errNoAnswer) || status.Code(err) == codes.DeadlineExceeded
	if ctx.Err() != nil && !noAnswer {
		// The client is gone, or doesn't need it anymore. Not a problem.
		return status.FromContextError(ctx.Err()).Err()
	}

	code, message := codes.Unavailable, "The microphone server has a problem. Try again later."
	switch status.Code(err) {
	case codes.NotFound:
		code, message = codes.NotFound, "The microphone isn't plugged in"
	case codes.ResourceExhausted:
		code, message = codes.ResourceExhausted, "The microphone server is too busy. Try again later."
	case codes.Unavailable:
		message = "The microphone server is offline"
	case codes.Unimplemented:
		message = "The microphone server doesn't support this yet. It has to be updated."
	}
	if noAnswer {
		code, message, err = codes.Unavailable, "The microphone server doesn't answer. Try again later.", errNoAnswer
	}
	log.Warn("Request to the microphone server at %s failed: %v", url, err)
	return status.Error(code, message)
}
