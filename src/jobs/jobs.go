// Package jobs does the work that is waiting in the database, and tries again if it fails
package jobs

import (
	"context"
	"iter"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// MaxTries is how many times to try before giving up. After that, the user has to try
// again.
const MaxTries = 5

// RetryPeriod is how long to wait before trying again. Shorter in the tests.
var RetryPeriod = 3 * time.Second

// ID is a job. Trying again after giving up is another turn, so it's another job.
type ID struct {
	UUID uuid.UUID
	Turn int64
}

// Queue is one kind of job
type Queue struct {
	// Gets every job that has to be done, and all of them again when that changes. If there
	// is a problem, then it's the last thing it gets.
	Watch func(ctx context.Context) iter.Seq2[[]ID, *genutil.Problem]

	// Does it once, and saves the result. The error is a status that is safe to send to
	// clients. OutOfRange and InvalidArgument mean that trying again doesn't help.
	Do func(ctx context.Context, id ID) error

	// Saves why it isn't done yet, and if we gave up
	SetProblem func(ctx context.Context, id ID, message string, giveUp bool) *genutil.Problem
}

// Run does every job. Notices by itself when there is a new one, so requests only change
// the database. Goes on with them after the server restarts. Blocks until the context is
// canceled.
//
// # Parameters
//
//   - ctx: Cancel it to stop. Jobs that aren't done are started again the next time.
func (q Queue) Run(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	stops := map[ID]context.CancelFunc{}

	for ctx.Err() == nil {
		for waiting, problem := range q.Watch(ctx) {
			// Already logged. The jobs go on while we try again.
			if problem != nil {
				break
			}

			wanted := map[ID]bool{}
			for _, id := range waiting {
				wanted[id] = true
			}
			for id, stop := range stops {
				if !wanted[id] {
					stop()
					delete(stops, id)
				}
			}
			for id := range wanted {
				if _, exists := stops[id]; exists {
					continue
				}
				jobCtx, stop := context.WithCancel(ctx)
				stops[id] = stop
				running.Go(func() { q.keepTrying(jobCtx, id) })
			}
		}
		Wait(ctx)
	}
}

// keepTrying tries until it's done, or until it gives up
func (q Queue) keepTrying(ctx context.Context, id ID) {
	for try := 1; ; try++ {
		err := q.Do(ctx, id)
		if err == nil || ctx.Err() != nil {
			return
		}
		code := status.Code(err)
		giveUp := try == MaxTries || code == codes.OutOfRange || code == codes.InvalidArgument
		// Otherwise the user would have to wait forever
		saveErr := Save(ctx, func() *genutil.Problem {
			return q.SetProblem(ctx, id, status.Convert(err).Message(), giveUp)
		})
		if saveErr != nil || giveUp || !Wait(ctx) {
			return
		}
	}
}

// Save tries to save something until it works, because making it took a while.
//
// # Parameters
//
//   - ctx: Cancel it to stop
//   - save:
//
// # Returns
//
//   - error: A status, only if the context was canceled
func Save(ctx context.Context, save func() *genutil.Problem) error {
	for save() != nil {
		if !Wait(ctx) {
			return status.FromContextError(ctx.Err()).Err()
		}
	}
	return nil
}

// Wait waits for the RetryPeriod. Returns false if the context is canceled.
func Wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(RetryPeriod):
		return true
	}
}
