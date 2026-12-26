package microphoneclient

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
)

// audioStream is what a microphone server sends audio with
type audioStream = grpc.ServerStreamingServer[genbackend.StreamAudioResponse]

// TestRequestErrors checks which status both requests give when something is wrong
// with the microphone server, that it's quick, and that the real error isn't in it
//
// # Parameters
//
//   - t:
func TestRequestErrors(t *testing.T) {
	answerTimeout = 500 * time.Millisecond

	// Accepts connections, but never says anything
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	fails := func(code codes.Code) string {
		err := status.Error(code, "secret")
		return microphonetest.Start(t, func(*genbackend.StreamAudioRequest, audioStream) error { return err },
			func(context.Context, *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
				return nil, err
			}).URL
	}
	hangs := microphonetest.Start(t, func(_ *genbackend.StreamAudioRequest, stream audioStream) error {
		<-stream.Context().Done()
		return nil
	}, func(ctx context.Context, _ *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	for name, test := range map[string]struct {
		url, message string
		want         codes.Code
	}{
		"offline":            {"http://127.0.0.1:1", "offline", codes.Unavailable},
		"silent":             {"http://" + silent.Addr().String(), "doesn't answer", codes.Unavailable},
		"hangs":              {hangs.URL, "doesn't answer", codes.Unavailable},
		"old version":        {microphonetest.Start(t, nil, nil).URL, "has to be updated", codes.Unavailable},
		"not found":          {fails(codes.NotFound), "isn't plugged in", codes.NotFound},
		"resource exhausted": {fails(codes.ResourceExhausted), "too busy", codes.ResourceExhausted},
		"internal":           {fails(codes.Internal), "has a problem", codes.Unavailable},
		"canceled by them":   {fails(codes.Canceled), "has a problem", codes.Unavailable},
		"unavailable":        {fails(codes.Unavailable), "offline", codes.Unavailable},
	} {
		started := time.Now()
		streamErr := StreamAudio(t.Context(), test.url, uuid.New(), func(*genmicrophone.AudioChunk) {})
		_, updateErr := UpdateMicrophoneSettings(t.Context(), test.url, &genbackend.UpdateMicrophoneSettingsRequest{})
		for request, err := range map[string]error{"stream": streamErr, "update": updateErr} {
			got := status.Convert(err)
			if got.Code() != test.want || !strings.Contains(got.Message(), test.message) || strings.Contains(got.Message(), "secret") {
				t.Errorf("%s, %s: got %v", name, request, err)
			}
		}
		if took := time.Since(started); took > 3*time.Second {
			t.Errorf("%s: took %s", name, took)
		}
	}
	microphonetest.Eventually(t, time.Second, "requests that timed out are closed", func() bool { return hangs.Connections.Load() == 0 })

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := StreamAudio(canceled, hangs.URL, uuid.New(), func(*genmicrophone.AudioChunk) {}); status.Code(err) != codes.Canceled {
		t.Errorf("canceled: got %v", err)
	}
}

// TestQuietMicrophone checks that we stop listening when the audio stops, but not
// while it keeps coming
//
// # Parameters
//
//   - t:
func TestQuietMicrophone(t *testing.T) {
	answerTimeout = 500 * time.Millisecond
	fake := microphonetest.Start(t, func(_ *genbackend.StreamAudioRequest, stream audioStream) error {
		// Together longer than the timeout
		for number := range 8 {
			time.Sleep(answerTimeout / 5)
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: microphonetest.MakeChunk(number)}); err != nil {
				return err
			}
		}
		<-stream.Context().Done()
		return nil
	}, nil)

	got := 0
	err := StreamAudio(t.Context(), fake.URL, uuid.New(), func(*genmicrophone.AudioChunk) { got++ })
	if status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "doesn't answer") || got != 8 {
		t.Errorf("got %d chunks, then %v", got, err)
	}
	microphonetest.Eventually(t, time.Second, "closed", func() bool { return fake.Streams.Load() == 0 && fake.Connections.Load() == 0 })
}
