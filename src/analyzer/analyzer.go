// Package analyzer gets the answers to the questions of analyses from transcription-ai, and
// saves them
package analyzer

import (
	"context"
	"iter"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aiclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// How long one try can take. Transcribing goes first, so it can have to wait for a while.
const timeout = time.Hour

// Run answers the questions of every analysis that isn't done according to the database, see
// jobs.Queue. Blocks until the context is canceled.
//
// # Parameters
//
//   - ctx: Cancel it to stop
//   - db: DB Client
//   - aiURL: URL of transcription-ai
func Run(ctx context.Context, db *mongo.Database, aiURL string) {
	jobs.Queue{
		Watch: func(ctx context.Context) iter.Seq2[[]jobs.ID, *genutil.Problem] {
			return repository.WatchRunningAnalyses(ctx, db)
		},
		Do: func(ctx context.Context, id jobs.ID) error { return analyze(ctx, db, aiURL, id) },
		SetProblem: func(ctx context.Context, id jobs.ID, message string, giveUp bool) *genutil.Problem {
			return repository.SetAnalysisProblem(ctx, db, id, message, giveUp)
		},
	}.Run(ctx)
}

// analyze asks everything that has no answer yet once, and saves the answers as they come in
func analyze(ctx context.Context, db *mongo.Database, aiURL string, id jobs.ID) error {
	current, problem := repository.FindAnalysis(ctx, db, id.UUID)
	if problem != nil {
		return status.Error(codes.Unavailable, problem.GetMessage())
	}
	if current == nil {
		return status.Error(codes.InvalidArgument, "The analysis was deleted")
	}
	said, problem := repository.GetChunks(ctx, db, current.TranscriptionUUID, 0)
	if problem != nil {
		return status.Error(codes.Unavailable, problem.GetMessage())
	}

	aiCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := aiclient.Analyze(aiCtx, aiURL, transcription.InOrder(said), analysis.Flatten(current.Questions), current.Known(), func(answers map[int]analysis.Answer) error {
		return jobs.Save(aiCtx, func() *genutil.Problem { return repository.AddAnswers(aiCtx, db, id, answers) })
	})
	if err != nil {
		return err
	}
	return jobs.Save(ctx, func() *genutil.Problem { return repository.FinishAnalysis(ctx, db, id) })
}
