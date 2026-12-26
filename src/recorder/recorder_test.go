package recorder

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
)

// TestRecorder records with a fake microphone and transcription-ai. Checks pausing, the
// times, problems, a restart of the server, and that nothing keeps running.
//
// # Parameters
//
//   - t:
func TestRecorder(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	retryPeriod = 50 * time.Millisecond

	var unplugged atomic.Bool
	mic := microphonetest.Start(t, func(req *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
		for number := 0; stream.Context().Err() == nil; number++ {
			if unplugged.Load() {
				return status.Error(codes.Unavailable, "secret")
			}
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: microphonetest.MakeChunk(number)}); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
		}
		return stream.Context().Err()
	}, nil)
	ai := aitest.Start(t)
	server := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: mic.URL, Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(ctx, db, server); problem != nil {
		t.Fatal(problem)
	}

	// Started a minute ago, like after a restart of the server
	started := time.Now().Add(-time.Minute)
	added := transcription.DBTranscription{
		UUID: uuid.New(), RoomUUID: uuid.New(), RoomName: "Exam 1",
		Microphone: room.Microphone{ServerUUID: server.UUID, UUID: uuid.New()},
		State:      gentranscription.RecordingState_RECORDING,
		ResumedMs:  new(started.UnixMilli()), Chunks: []transcription.Chunk{},
	}
	if problem := repository.AddTranscription(ctx, db, added); problem != nil {
		t.Fatal(problem)
	}

	recorder := New(db, ai.URL)
	runCtx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { recorder.Run(runCtx); close(ended) }()
	defer func() { stop(); <-ended }()

	const soon = 5 * time.Second
	hasDraft := func() bool { draft, _ := recorder.Draft(added.UUID); return draft != nil }
	chunks := func() []transcription.Chunk {
		found, problem := repository.GetChunks(ctx, db, added.UUID, 0)
		if problem != nil {
			t.Fatal(problem)
		}
		return found
	}
	change := func(state gentranscription.RecordingState) *transcription.DBTranscription {
		t.Helper()
		changed, _, problem := repository.ChangeRecordingState(ctx, db, added.UUID, state, time.Now())
		if problem != nil {
			t.Fatal(problem)
		}
		return changed
	}
	problem := func() string {
		found, _ := repository.FindTranscription(ctx, db, added.UUID)
		if found == nil || found.Problem == nil {
			return ""
		}
		return *found.Problem
	}
	idle := func() bool { return mic.Streams.Load() == 0 && ai.Streams.Load() == 0 }

	microphonetest.Eventually(t, soon, "it goes on after a restart", hasDraft)
	paused := change(gentranscription.RecordingState_PAUSED)
	microphonetest.Eventually(t, soon, "the last text is saved after a pause", func() bool { return len(chunks()) == 1 && !hasDraft() })
	microphonetest.Eventually(t, soon, "nothing listens during a pause", idle)
	if at := chunks()[0].TimeDiffMs; at < 60_000 || at > 65_000 {
		t.Errorf("the first text is at %d ms, want about a minute", at)
	}

	time.Sleep(300 * time.Millisecond)
	change(gentranscription.RecordingState_RECORDING)
	microphonetest.Eventually(t, soon, "it goes on after a pause", hasDraft)

	unplugged.Store(true)
	microphonetest.Eventually(t, soon, "it shows that the microphone doesn't work", func() bool {
		return strings.Contains(problem(), "It may be unplugged")
	})
	microphonetest.Eventually(t, soon, "what was said before is saved", func() bool { return len(chunks()) == 2 })
	// The pause doesn't count
	if at := chunks()[1].TimeDiffMs - paused.LengthMs; at < 0 || at > 250 {
		t.Errorf("the text after the pause is %d ms after it, want almost 0", at)
	}
	unplugged.Store(false)
	microphonetest.Eventually(t, soon, "it goes on when the microphone works", func() bool { return problem() == "" && hasDraft() })

	ai.Broken.Store(true)
	microphonetest.Eventually(t, soon, "it shows that transcription-ai doesn't work", func() bool {
		return problem() == "The transcription service is offline or has a problem."
	})
	for range 30 {
		if problem() == "" {
			t.Fatal("the problem went away before it was solved")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ai.Broken.Store(false)
	microphonetest.Eventually(t, soon, "it goes on when transcription-ai works", func() bool { return problem() == "" && hasDraft() })

	before := len(chunks())
	change(gentranscription.RecordingState_STOPPED)
	microphonetest.Eventually(t, soon, "the last text is saved after it's stopped", func() bool { return len(chunks()) == before+1 })
	microphonetest.Eventually(t, soon, "nothing listens after it's stopped", idle)
}

// TestSend checks that the oldest audio is dropped if transcription-ai is too slow
//
// # Parameters
//
//   - t:
func TestSend(t *testing.T) {
	audio := make(chan *genmicrophone.AudioChunk, 3)
	for number := range 5 {
		send(audio, microphonetest.MakeChunk(number))
	}
	close(audio)
	want := int64(2 * microphonetest.ChunkSamples)
	for chunk := range audio {
		if chunk.FirstSample != want {
			t.Errorf("got the audio at %d, want %d", chunk.FirstSample, want)
		}
		want += microphonetest.ChunkSamples
	}
	if want != 5*microphonetest.ChunkSamples {
		t.Errorf("it ends at %d", want)
	}
}

// TestWaitUntilDone checks that slow text is waited for, and that it only gives up if
// nothing comes at all
//
// # Parameters
//
//   - t:
func TestWaitUntilDone(t *testing.T) {
	before := stuckTimeout
	stuckTimeout = 200 * time.Millisecond
	defer func() { stuckTimeout = before }()

	// Takes much longer than the timeout
	done, received := make(chan struct{}), make(chan struct{})
	go func() {
		for range 10 {
			time.Sleep(50 * time.Millisecond)
			received <- struct{}{}
		}
		close(done)
	}()
	New(nil, "").waitUntilDone(uuid.New(), done, received, func() { t.Error("it didn't wait for slow text") })

	stopped := make(chan struct{})
	New(nil, "").waitUntilDone(uuid.New(), stopped, nil, func() { close(stopped) })
	select {
	case <-stopped:
	default:
		t.Error("it didn't stop")
	}
}
