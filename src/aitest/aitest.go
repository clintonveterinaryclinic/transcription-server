// Package aitest has a fake transcription-ai for tests
package aitest

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	genbackendanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/analysis/v1"
	genbackendchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/chat/v1"
	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/transcription/v1"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
)

// Server is a fake transcription-ai. Every chunk of audio changes the draft, and
// everything that was said is one final text at the end. The answer in a chat repeats the
// last message. An analysis picks the last option, and repeats open questions. Nothing is
// mentioned about a question with "nothing" in it.
type Server struct {
	genbackend.UnimplementedTranscriptionBackendServer
	genbackendchat.UnimplementedChatBackendServer
	genbackendanalysis.UnimplementedAnalysisBackendServer

	// Where to connect to it
	URL string

	// If it should refuse new streams, and end the ones that are open
	Broken atomic.Bool

	// How many streams are open right now
	Streams atomic.Int32

	// Everything in the last chat that asked for an answer, and how often that was
	Asked      atomic.Pointer[[]*genchat.ChatChunk]
	TimesAsked atomic.Int32

	// The last analysis
	Analyzed atomic.Pointer[genbackendanalysis.AnalyzeRequest]

	// If answers should stop halfway, until this is false again
	Slow atomic.Bool
}

// Start runs a fake transcription-ai until the test ends.
//
// # Parameters
//
//   - t:
//
// # Returns
//
//   - *Server:
func Start(t *testing.T) *Server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &Server{URL: "http://" + listener.Addr().String()}
	server := grpc.NewServer()
	genbackend.RegisterTranscriptionBackendServer(server, fake)
	genbackendchat.RegisterChatBackendServer(server, fake)
	genbackendanalysis.RegisterAnalysisBackendServer(server, fake)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	return fake
}

// TranscribeStream is what the transcription server calls
func (s *Server) TranscribeStream(stream grpc.BidiStreamingServer[genbackend.TranscribeStreamRequest, genbackend.TranscribeStreamResponse]) error {
	broken := status.Error(codes.Internal, "secret")
	if s.Broken.Load() {
		return broken
	}
	s.Streams.Add(1)
	defer s.Streams.Add(-1)
	if err := stream.SendHeader(metadata.MD{}); err != nil {
		return err
	}

	const samplesPerMs = 16
	var said *genbackend.Segment
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if s.Broken.Load() {
			return broken
		}
		start := req.GetChunk().GetFirstSample() / samplesPerMs
		if said == nil {
			said = &genbackend.Segment{StartMs: start}
		}
		said.EndMs = start + int64(len(req.GetChunk().GetSamples())/2/samplesPerMs)
		said.Text = fmt.Sprintf("draft until %d", said.EndMs)
		if err := stream.Send(&genbackend.TranscribeStreamResponse{Draft: said}); err != nil {
			return err
		}
	}
	if said == nil {
		return nil
	}
	said.Text = "final"
	return stream.Send(&genbackend.TranscribeStreamResponse{Final: []*genbackend.Segment{said}})
}

// Chat is what the transcription server calls. A message with "too long" in it is too long.
func (s *Server) Chat(req *genbackendchat.ChatRequest, stream grpc.ServerStreamingServer[genbackendchat.ChatResponse]) error {
	s.Asked.Store(&req.Chunks)
	s.TimesAsked.Add(1)
	if s.Broken.Load() {
		return status.Error(codes.Internal, "secret")
	}
	message := req.Chunks[len(req.Chunks)-1].Text
	if strings.Contains(message, "too long") {
		return status.Error(codes.OutOfRange, "secret")
	}
	if err := stream.Send(&genbackendchat.ChatResponse{Text: "You said: "}); err != nil {
		return err
	}
	for s.Slow.Load() {
		if stream.Context().Err() != nil {
			return stream.Context().Err()
		}
		time.Sleep(5 * time.Millisecond)
	}
	return stream.Send(&genbackendchat.ChatResponse{Text: message})
}

// Analyze is what the transcription server calls. Sends one answer at a time, and stops after
// the first one while it's slow.
func (s *Server) Analyze(req *genbackendanalysis.AnalyzeRequest, stream grpc.ServerStreamingServer[genbackendanalysis.AnalyzeResponse]) error {
	s.Analyzed.Store(req)
	s.TimesAsked.Add(1)
	picked := map[int32]*int32{}
	known := map[int32]bool{}
	for _, answer := range req.Known {
		known[answer.Question] = true
		picked[answer.Question] = nil
		if result, isOption := answer.Result.(*genbackendanalysis.Answer_Option); isOption {
			picked[answer.Question] = &result.Option
		}
	}
	for i, question := range req.Questions {
		index := int32(i)
		if known[index] {
			continue
		}
		if parent := question.Parent; parent != nil {
			option, asked := picked[parent.Question]
			if !asked || (option == nil) != (parent.Option == nil) || option != nil && *option != *parent.Option {
				continue
			}
		}
		if i > 0 {
			for s.Slow.Load() {
				if stream.Context().Err() != nil {
					return stream.Context().Err()
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		if s.Broken.Load() {
			return status.Error(codes.Internal, "secret")
		}
		answer := &genbackendanalysis.Answer{Question: index}
		picked[index] = nil
		if len(question.Options) > 0 {
			answer.Confidence = new(float32(0.75))
		}
		if !strings.Contains(question.Text, "nothing") {
			if len(question.Options) > 0 {
				last := int32(len(question.Options) - 1)
				picked[index] = &last
				answer.Result = &genbackendanalysis.Answer_Option{Option: last}
			} else {
				answer.Result = &genbackendanalysis.Answer_Text{Text: "about " + question.Text}
			}
		}
		if err := stream.Send(&genbackendanalysis.AnalyzeResponse{Answers: []*genbackendanalysis.Answer{answer}}); err != nil {
			return err
		}
	}
	return nil
}
