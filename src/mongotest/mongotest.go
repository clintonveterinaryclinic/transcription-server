// Package mongotest makes databases for tests
package mongotest

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// NewDB connects to the MongoDB in the environment and returns a new, empty
// database with the user indexes. It is dropped when the test ends, so the
// database in MONGO_DB is never touched. Skips the test if the environment
// isn't set, see local-dev/env.
//
// # Parameters
//
//   - t:
//
// # Returns
//
//   - *mongo.Database:
func NewDB(t *testing.T) *mongo.Database {
	t.Helper()
	if os.Getenv("MONGO_REPLICA_URIS") == "" {
		t.Skip("MONGO_REPLICA_URIS is not set, skipping tests that need MongoDB")
	}

	// The account of the server can only use MONGO_DB
	cfg := *config.GetServerConfig()
	cfg.MongoUsername = os.Getenv("MONGO_INITDB_ROOT_USERNAME")
	cfg.MongoPassword = os.Getenv("MONGO_INITDB_ROOT_PASSWORD")

	client := mongowrap.GetClient(&cfg, model.NewRegistry())
	db := client.Database("server_test_" + uuid.NewString())
	t.Cleanup(func() {
		// t.Context() is already canceled during cleanup
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(ctx); err != nil {
			t.Errorf("unable to drop %s: %v", db.Name(), err)
		}
		if err := client.Disconnect(ctx); err != nil {
			t.Errorf("unable to disconnect: %v", err)
		}
	})
	user.ApplyIndexes(t.Context(), db)
	return db
}
