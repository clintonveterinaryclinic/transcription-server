// Package microphonetest has a fake microphone server for tests
package microphonetest

import (
	"context"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
)

// ChunkSamples is how much audio is in a chunk of StreamChunks, 40 ms
const ChunkSamples = 640

// Server is a fake microphone server. Requests without a function return Unimplemented.
type Server struct {
	genbackend.UnimplementedMicrophoneBackendServer

	// Where to connect to it
	URL string

	// How many StreamAudio requests and connections are open right now
	Streams, Connections atomic.Int32

	stream func(*genbackend.StreamAudioRequest, grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error
	update func(context.Context, *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error)
}

// Start runs a fake microphone server until the test ends.
//
// # Parameters
//
//   - t:
//   - stream: What StreamAudio does, for example StreamChunks. Can be nil.
//   - update: What UpdateMicrophoneSettings does. Can be nil.
//
// # Returns
//
//   - *Server:
func Start(t *testing.T,
	stream func(*genbackend.StreamAudioRequest, grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error,
	update func(context.Context, *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error),
) *Server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &Server{URL: "http://" + listener.Addr().String(), stream: stream, update: update}
	server := grpc.NewServer()
	genbackend.RegisterMicrophoneBackendServer(server, fake)
	go server.Serve(countingListener{Listener: listener, open: &fake.Connections})
	t.Cleanup(server.Stop)
	return fake
}

// StreamAudio is what the transcription server calls
func (s *Server) StreamAudio(req *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
	s.Streams.Add(1)
	defer s.Streams.Add(-1)
	if s.stream == nil {
		return s.UnimplementedMicrophoneBackendServer.StreamAudio(req, stream)
	}
	return s.stream(req, stream)
}

// UpdateMicrophoneSettings is what the transcription server calls
func (s *Server) UpdateMicrophoneSettings(ctx context.Context, req *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
	if s.update == nil {
		return s.UnimplementedMicrophoneBackendServer.UpdateMicrophoneSettings(ctx, req)
	}
	return s.update(ctx, req)
}

// MakeChunk makes the audio with this number, counting from 0. Every chunk is
// different, and has ChunkSamples samples.
func MakeChunk(number int) *genmicrophone.AudioChunk {
	samples := make([]byte, 0, ChunkSamples*2)
	for i := range ChunkSamples {
		samples = binary.LittleEndian.AppendUint16(samples, uint16(number*31+i))
	}
	return &genmicrophone.AudioChunk{Samples: samples, FirstSample: int64(number * ChunkSamples)}
}

// StreamChunks makes a StreamAudio that sends MakeChunk 0, 1, 2 and so on, until the
// client is gone.
//
// # Parameters
//
//   - period: How long to wait before each one. In real time that's 40 ms.
//
// # Returns
//
//   - func: For Start
func StreamChunks(period time.Duration) func(*genbackend.StreamAudioRequest, grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
	return func(_ *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
		for number := 0; ; number++ {
			select {
			case <-stream.Context().Done():
				return stream.Context().Err()
			case <-time.After(period):
			}
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: MakeChunk(number)}); err != nil {
				return err
			}
		}
	}
}

// Eventually fails the test if the condition doesn't become true.
//
// # Parameters
//
//   - t:
//   - within: How long it can take
//   - name: What should happen
//   - condition:
func Eventually(t *testing.T, within time.Duration, name string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !condition(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: didn't happen", name)
		}
	}
}

// Counts how many of its connections are open
type countingListener struct {
	net.Listener
	open *atomic.Int32
}

func (l countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.open.Add(1)
	return &countedConn{Conn: conn, open: l.open}, nil
}

type countedConn struct {
	net.Conn
	open   *atomic.Int32
	closed atomic.Bool
}

func (c *countedConn) Close() error {
	if !c.closed.Swap(true) {
		c.open.Add(-1)
	}
	return c.Conn.Close()
}
