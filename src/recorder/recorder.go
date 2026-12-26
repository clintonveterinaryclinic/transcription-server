// Package recorder sends the audio of rooms that are being recorded to transcription-ai,
// and saves the text. The audio itself is never saved.
package recorder

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aiclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/drafts"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/transcription/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
)

const samplesPerMs = 16

// How many pieces of audio can wait if transcription-ai is slow, before the oldest is
// dropped. About 20 seconds, they are 40 ms each.
const maxWaitingChunks = 500

// How long to wait before trying again, when a microphone or transcription-ai doesn't
// work. Shorter in the tests.
var retryPeriod = 3 * time.Second

// How long transcription-ai can take to send anything, after a recording is paused or
// stopped. We always wait for the last text, however long that takes, so this is only for
// when it's stuck. Shorter in the tests.
var stuckTimeout = 5 * time.Minute

// Recorder keeps the recordings running that are in the database
type Recorder struct {
	db    *mongo.Database
	aiURL string

	// What is being said right now
	drafts *drafts.Drafts[*gentranscription.TranscriptionChunk]

	// How many runs of each transcription aren't finished yet
	mutex      sync.Mutex
	unfinished map[uuid.UUID]int
}

// New makes a recorder. It does nothing until Run.
//
// # Parameters
//
//   - db: DB Client
//   - aiURL: URL of transcription-ai
//
// # Returns
//
//   - *Recorder:
func New(db *mongo.Database, aiURL string) *Recorder {
	return &Recorder{db: db, aiURL: aiURL, drafts: drafts.New[*gentranscription.TranscriptionChunk](), unfinished: map[uuid.UUID]int{}}
}

// Draft gets what is being said right now in a transcription.
//
// # Parameters
//
//   - transcriptionUUID:
//
// # Returns
//
//   - *gentranscription.TranscriptionChunk: Nil if there isn't anything. Don't change it.
//   - <-chan struct{}: Closed when there is a new draft, or when text was saved
func (r *Recorder) Draft(transcriptionUUID uuid.UUID) (*gentranscription.TranscriptionChunk, <-chan struct{}) {
	return r.drafts.Get(transcriptionUUID)
}

// IsFinished is if all of the text of a stopped transcription is saved. The last text can
// take a while after it's stopped.
//
// # Parameters
//
//   - transcriptionUUID:
//
// # Returns
//
//   - bool:
func (r *Recorder) IsFinished(transcriptionUUID uuid.UUID) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.unfinished[transcriptionUUID] == 0
}

// addUnfinished changes how many runs of a transcription aren't finished yet
func (r *Recorder) addUnfinished(transcriptionUUID uuid.UUID, number int) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.unfinished[transcriptionUUID] += number
	if r.unfinished[transcriptionUUID] == 0 {
		delete(r.unfinished, transcriptionUUID)
	}
}

// run is a part of a recording without pauses
type run struct {
	transcriptionUUID uuid.UUID
	resumedMs         int64
}

// Run records every transcription that should be recording according to the database.
// Notices by itself when one is started, paused, resumed, or stopped, so requests only
// change the database. Goes on with them after the server restarts. Blocks until the
// context is canceled.
//
// # Parameters
//
//   - ctx: Cancel it to stop. The recordings stay the way they are in the database.
func (r *Recorder) Run(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	stops := map[run]context.CancelFunc{}

	for ctx.Err() == nil {
		for active, problem := range repository.WatchActiveTranscriptions(ctx, r.db) {
			// Already logged. The recordings go on while we try again.
			if problem != nil {
				break
			}

			recording := map[run]transcription.DBTranscription{}
			for _, current := range active {
				if current.ResumedMs != nil {
					recording[run{current.UUID, *current.ResumedMs}] = current
				}
			}
			for id, stop := range stops {
				if _, exists := recording[id]; !exists {
					stop()
					delete(stops, id)
				}
			}
			for id, current := range recording {
				if _, exists := stops[id]; exists {
					continue
				}
				runCtx, stop := context.WithCancel(ctx)
				stops[id] = stop
				r.addUnfinished(id.transcriptionUUID, 1)
				running.Go(func() {
					defer r.addUnfinished(id.transcriptionUUID, -1)
					r.keepRecording(runCtx, current)
				})
			}
		}
		wait(ctx)
	}
}

// keepRecording records until the context is canceled. Tries again every time that it
// doesn't work, and saves why.
func (r *Recorder) keepRecording(ctx context.Context, current transcription.DBTranscription) {
	for {
		err := r.record(ctx, current)
		if ctx.Err() != nil {
			return
		}
		r.saveProblem(ctx, current.UUID, err)
		if !wait(ctx) {
			return
		}
	}
}

func (r *Recorder) saveProblem(ctx context.Context, transcriptionUUID uuid.UUID, err error) {
	message := status.Convert(err).Message()
	repository.SetRecordingProblem(ctx, r.db, transcriptionUUID, &message)
}

// record sends the audio of the microphone to transcription-ai, and saves the text.
//
// # Parameters
//
//   - ctx: Cancel it when the recording is paused or stopped. This still waits for the text of what was already said.
//   - current: The transcription
//
// # Returns
//
//   - error: Why it ended, as a status that is safe to send to clients. Never nil.
func (r *Recorder) record(ctx context.Context, current transcription.DBTranscription) error {
	server, problem := repository.FindMicrophoneServerByUUID(ctx, r.db, current.Microphone.ServerUUID)
	if problem != nil {
		return status.Error(codes.Unavailable, problem.GetMessage())
	}
	if server == nil {
		return status.Error(codes.NotFound, "The microphone server was deleted.")
	}

	microphoneCtx, stopMicrophone := context.WithCancelCause(ctx)
	defer stopMicrophone(nil)
	// Not canceled with the recording, because the last text comes after that
	aiCtx, stopAI := context.WithCancel(context.WithoutCancel(ctx))
	defer stopAI()

	// Only when both of them work, otherwise the problem would come and go every time we try
	var working atomic.Int32
	works := func() {
		if working.Add(1) == 2 {
			repository.SetRecordingProblem(ctx, r.db, current.UUID, nil)
		}
	}

	audio := make(chan *genmicrophone.AudioChunk, maxWaitingChunks)
	received := make(chan struct{}, 1)
	var transcribing sync.WaitGroup
	transcribing.Go(func() {
		err := aiclient.Transcribe(aiCtx, r.aiURL, audio, works, func(response *genbackend.TranscribeStreamResponse) {
			r.save(aiCtx, current.UUID, response)
			select {
			case received <- struct{}{}:
			default:
			}
		})
		// There is no use for the audio anymore. Does nothing if the microphone stopped first.
		stopMicrophone(err)
	})

	first := true
	// So the times are right, also after a pause or a problem
	var start int64
	err := microphoneclient.StreamAudio(microphoneCtx, server.URL, current.Microphone.UUID, func(chunk *genmicrophone.AudioChunk) {
		if first {
			first = false
			start = max(0, current.LengthMs+time.Now().UnixMilli()-*current.ResumedMs)*samplesPerMs - chunk.FirstSample
			works()
		}
		chunk.FirstSample += start
		send(audio, chunk)
	})
	if cause := context.Cause(microphoneCtx); cause != nil && ctx.Err() == nil {
		// It was transcription-ai
		err = cause
	}
	if ctx.Err() == nil {
		// Right away, the last text can take a while
		r.saveProblem(ctx, current.UUID, err)
	}

	close(audio)
	done := make(chan struct{})
	go func() { transcribing.Wait(); close(done) }()
	r.waitUntilDone(current.UUID, done, received, stopAI)
	r.drafts.Set(current.UUID, nil)
	return err
}

// waitUntilDone waits for the last text of a recording. Only gives up on it if nothing
// was received for the stuckTimeout.
//
// # Parameters
//
//   - transcriptionUUID: For the log
//   - done: Closed when all of the text is there, or when it was stopped
//   - received: Gets something every time that transcription-ai sent something
//   - stop: Makes it stop, so done is closed
func (r *Recorder) waitUntilDone(transcriptionUUID uuid.UUID, done, received <-chan struct{}, stop func()) {
	for {
		select {
		case <-done:
			return
		case <-received:
		case <-time.After(stuckTimeout):
			log.Error("transcription-ai is stuck, so the last text of transcription %s is lost", transcriptionUUID)
			stop()
			<-done
			return
		}
	}
}

// send adds audio to the ones that are waiting. If there are too many, the oldest is
// dropped. transcription-ai counts lost audio as silence.
func send(audio chan *genmicrophone.AudioChunk, chunk *genmicrophone.AudioChunk) {
	for {
		select {
		case audio <- chunk:
			return
		default:
		}
		// It may have been sent in the meantime
		select {
		case <-audio:
		default:
		}
	}
}

// save saves the text that won't change anymore, and shows the rest as a draft
func (r *Recorder) save(ctx context.Context, transcriptionUUID uuid.UUID, response *genbackend.TranscribeStreamResponse) {
	var chunks []transcription.Chunk
	for _, segment := range response.GetFinal() {
		chunks = append(chunks, transcription.Chunk{TimeDiffMs: segment.GetStartMs(), Text: segment.GetText()})
	}
	// Try again, because this is the only copy
	for len(chunks) > 0 && repository.AddChunks(ctx, r.db, transcriptionUUID, chunks) != nil {
		if !wait(ctx) {
			log.Error("Lost some text of transcription %s", transcriptionUUID)
			break
		}
	}

	var draft *gentranscription.TranscriptionChunk
	if response.GetDraft() != nil {
		draft = &gentranscription.TranscriptionChunk{TimeDiffMs: response.GetDraft().GetStartMs(), Text: response.GetDraft().GetText()}
	}
	r.drafts.Set(transcriptionUUID, draft)
}

// wait waits for the retryPeriod. Returns false if the context is canceled.
func wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(retryPeriod):
		return true
	}
}
