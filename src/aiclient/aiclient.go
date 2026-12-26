// Package aiclient connects to transcription-ai, which turns speech into text. It never
// connects to us, and clients never connect to it.
package aiclient

import (
	"context"
	"errors"
	"io"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/transcription/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
)

// Transcribe turns audio into text while it comes in. Blocks until all of it is done.
//
// # Parameters
//
//   - ctx: Cancel it to stop right away. To also get the text of what was already said, close audio instead.
//   - url: URL of transcription-ai
//   - audio: Close it when there won't be more. Not emptied if there is a problem.
//   - accepted: Called once, when it starts listening
//   - receive: Gets everything it sends, in order
//
// # Returns
//
//   - error: A status that is safe to send to clients. Nil if everything was transcribed.
func Transcribe(ctx context.Context, url string, audio <-chan *genmicrophone.AudioChunk, accepted func(), receive func(*genbackend.TranscribeStreamResponse)) error {
	conn, err := microphoneclient.Dial(url)
	if err != nil {
		return makeSafe(ctx, url, err)
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := genbackend.NewTranscriptionBackendClient(conn).TranscribeStream(ctx)
	if err != nil {
		return makeSafe(ctx, url, err)
	}

	go func() {
		defer stream.CloseSend()
		for {
			select {
			// The stream ended
			case <-stream.Context().Done():
				return
			case chunk, more := <-audio:
				// Recv has the reason if it doesn't work
				if !more || stream.Send(&genbackend.TranscribeStreamRequest{Chunk: chunk}) != nil {
					return
				}
			}
		}
	}()
	// It sends the headers right away if it accepts the stream. If it doesn't, then Recv
	// has the reason.
	if header, err := stream.Header(); err == nil && header != nil {
		accepted()
	}
	for {
		response, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return makeSafe(ctx, url, err)
		}
		receive(response)
	}
}

// makeSafe makes the status that clients can see. The real error is only logged,
// because it can have things like addresses in it.
func makeSafe(ctx context.Context, url string, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	log.Warn("Request to transcription-ai at %s failed: %v", url, err)
	if status.Code(err) == codes.ResourceExhausted {
		return status.Error(codes.Unavailable, "The transcription service is too busy.")
	}
	return status.Error(codes.Unavailable, "The transcription service is offline or has a problem.")
}
