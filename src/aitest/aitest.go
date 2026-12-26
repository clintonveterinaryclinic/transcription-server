// Package aitest has a fake transcription-ai for tests
package aitest

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/transcription/v1"
)

// Server is a fake transcription-ai. Every chunk of audio changes the draft, and
// everything that was said is one final text at the end.
type Server struct {
	genbackend.UnimplementedTranscriptionBackendServer

	// Where to connect to it
	URL string

	// If it should refuse new streams, and end the ones that are open
	Broken atomic.Bool

	// How many streams are open right now
	Streams atomic.Int32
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
