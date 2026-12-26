package aiclient

import (
	"context"
	"errors"
	"io"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/chat/v1"
)

// Chat gets the answer to the last message of a chat. Blocks until it's complete.
//
// # Parameters
//
//   - ctx: Cancel it to stop right away
//   - url: URL of transcription-ai
//   - chunks: The whole chat
//   - receive: Gets every new piece of the answer, in order
//
// # Returns
//
//   - error: A status that is safe to send to clients. Nil if the answer is complete.
func Chat(ctx context.Context, url string, chunks []chat.Chunk, receive func(string)) error {
	conn, err := microphoneclient.Dial(url)
	if err != nil {
		return makeQuestionSafe(ctx, url, "chat", err)
	}
	defer conn.Close()
	req := &genbackend.ChatRequest{}
	for _, chunk := range chunks {
		req.Chunks = append(req.Chunks, chunk.ToProto())
	}
	stream, err := genbackend.NewChatBackendClient(conn).Chat(ctx, req)
	if err != nil {
		return makeQuestionSafe(ctx, url, "chat", err)
	}
	for {
		response, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return makeQuestionSafe(ctx, url, "chat", err)
		}
		receive(response.GetText())
	}
}

// makeQuestionSafe is makeSafe for chats and analyses. What it was is only for the log.
// OutOfRange and InvalidArgument mean that trying again doesn't help.
func makeQuestionSafe(ctx context.Context, url, what string, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		log.Warn("transcription-ai at %s took too long for a request of a %s", url, what)
		return status.Error(codes.Unavailable, "The AI took too long to answer.")
	}
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	// The error can't have what was said in it, transcription-ai makes sure of that
	log.Warn("Request of a %s to transcription-ai at %s failed: %v", what, url, err)
	switch status.Code(err) {
	case codes.OutOfRange:
		return status.Error(codes.OutOfRange, "This is too long for the AI.")
	case codes.InvalidArgument:
		return status.Error(codes.InvalidArgument, "The AI can't answer this.")
	case codes.ResourceExhausted:
		return status.Error(codes.Unavailable, "The AI is too busy.")
	}
	return status.Error(codes.Unavailable, "The AI is offline or has a problem.")
}
