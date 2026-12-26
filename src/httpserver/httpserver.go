// Package httpserver is the HTTP server, that other programs use to call webhooks. The app
// uses gRPC instead.
package httpserver

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/webhook"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// How long a call can take
const callTimeout = 15 * time.Second

// New makes the HTTP server. It does nothing until Serve.
//
// # Parameters
//
//   - db: DB Client
//
// # Returns
//
//   - *http.Server:
func New(db *mongo.Database) *http.Server {
	mux := http.NewServeMux()
	// Only POST. Some programs open every link they see, like chat apps that show a preview,
	// and that would start a recording.
	mux.HandleFunc("POST "+webhook.Path+"{uuid}", func(w http.ResponseWriter, r *http.Request) {
		callWebhook(w, r, db)
	})
	return &http.Server{
		Handler: mux,
		// So nobody can keep connections busy by being slow
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      callTimeout + 10*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
}

// callWebhook does the action of a webhook. The body of the request isn't used. Never log
// the path, because everyone who knows it can call the webhook.
//
// # Parameters
//
//   - w:
//   - r:
//   - db: DB Client
func callWebhook(w http.ResponseWriter, r *http.Request, db *mongo.Database) {
	// Goes on if the client doesn't wait for the answer
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), callTimeout)
	defer cancel()

	if problem := service.SvcCallWebhook(ctx, db, r.PathValue("uuid")); problem != nil {
		http.Error(w, problem.GetMessage(), statusOf(problem))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "OK\n")
}

// statusOf is the HTTP status for a problem
func statusOf(problem *genutil.Problem) int {
	switch problem.GetProblemType() {
	case genutil.ProblemType_NOT_FOUND:
		return http.StatusNotFound
	case genutil.ProblemType_SERVER_ERROR:
		return http.StatusServiceUnavailable
	default:
		// Nothing is wrong with the request, but the room or the webhook doesn't allow it now
		return http.StatusConflict
	}
}
