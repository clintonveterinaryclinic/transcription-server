// Package answerer gets the answers for chats from transcription-ai, and saves them
package answerer

import (
	"context"
	"iter"
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aiclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/drafts"
	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// How long an answer can take, also waiting for other chats
const answerTimeout = 10 * time.Minute

// How often watchers get to see more of an answer
const draftPeriod = 100 * time.Millisecond

// Answerer answers the chats that are waiting for an answer in the database
type Answerer struct {
	db     *mongo.Database
	aiURL  string
	drafts *drafts.Drafts[string]
}

// New makes an answerer. It does nothing until Run.
//
// # Parameters
//
//   - db: DB Client
//   - aiURL: URL of transcription-ai
//
// # Returns
//
//   - *Answerer:
func New(db *mongo.Database, aiURL string) *Answerer {
	return &Answerer{db: db, aiURL: aiURL, drafts: drafts.New[string]()}
}

// Draft gets the answer that is being written in a chat.
//
// # Parameters
//
//   - chatUUID:
//
// # Returns
//
//   - string: What there is so far. Empty if there isn't anything.
//   - <-chan struct{}: Closed when there is more, or when it was saved
func (a *Answerer) Draft(chatUUID uuid.UUID) (string, <-chan struct{}) {
	return a.drafts.Get(chatUUID)
}

// Run answers every chat that needs it according to the database, see jobs.Queue. Blocks
// until the context is canceled.
//
// # Parameters
//
//   - ctx: Cancel it to stop. Answers that aren't complete are lost, and asked again the next time.
func (a *Answerer) Run(ctx context.Context) {
	jobs.Queue{
		Watch: func(ctx context.Context) iter.Seq2[[]jobs.ID, *genutil.Problem] {
			return repository.WatchUnansweredChats(ctx, a.db)
		},
		Do: a.answer,
		SetProblem: func(ctx context.Context, id jobs.ID, message string, giveUp bool) *genutil.Problem {
			return repository.SetAnswerProblem(ctx, a.db, id.UUID, id.Turn, message, giveUp)
		},
	}.Run(ctx)
}

// answer asks once, and saves the answer.
//
// # Parameters
//
//   - ctx: Cancel it to stop
//   - id:
//
// # Returns
//
//   - error: A status that is safe to send to clients. Nil if the answer was saved.
func (a *Answerer) answer(ctx context.Context, id jobs.ID) error {
	chunks, problem := repository.GetChatChunks(ctx, a.db, id.UUID, 0)
	if problem != nil {
		return status.Error(codes.Unavailable, problem.GetMessage())
	}
	aiCtx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	// After it's saved, so watchers never miss it
	defer a.drafts.Set(id.UUID, "")
	var text strings.Builder
	var shown time.Time
	err := aiclient.Chat(aiCtx, a.aiURL, chunks, func(piece string) {
		text.WriteString(piece)
		if time.Since(shown) >= draftPeriod {
			shown = time.Now()
			a.drafts.Set(id.UUID, text.String())
		}
	})
	if err != nil {
		return err
	}
	answer := chat.Chunk{Actor: genchat.Actor_AI, Text: strings.TrimSpace(text.String())}
	if answer.Text == "" {
		log.Warn("The answer in chat %s is empty", id.UUID)
		return status.Error(codes.Unavailable, "The AI didn't answer.")
	}
	return jobs.Save(ctx, func() *genutil.Problem {
		answer.Time = time.Now().Unix()
		return repository.AddAnswer(ctx, a.db, id.UUID, id.Turn, answer)
	})
}
