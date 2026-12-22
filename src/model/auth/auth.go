package auth

import (
	"context"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where session tokens are stored
const Collection = "session_tokens"

type SessionToken struct {
	UUID               uuid.UUID `bson:"_id"`
	HashedSessionToken string    `bson:"hashed_session_token"`
	UserUUID           uuid.UUID `bson:"user_uuid"`
	Expiration         time.Time `bson:"expiration"`
	DeviceName         string    `bson:"device_name"`
}

// ApplyIndexes creates the indexes on the session tokens collection. Does
// nothing if they already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// Index on the session token
		{
			Keys:    bson.D{{Key: "hashed_session_token", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// Index on the user uuids
		{
			Keys: bson.D{{Key: "user_uuid", Value: 1}},
		},
		{
			// We are just going to ignore that the sessions don't expire right at the expiration time.
			// If someone really needs their session gone they should logout everywhere.
			Keys:    bson.D{{Key: "expiration", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(0),
		},
	})
	if err != nil {
		log.Error("Unable to apply session token indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
