package user

import (
	"context"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where users are stored
const Collection = "users"

type DBUser struct {
	UUID           uuid.UUID          `bson:"_id"`
	Username       string             `bson:"username"`
	HashedPassword string             `bson:"hashed_password"`
	Privileges     genuser.Privileges `bson:"privileges"`
	UserCode       *int               `bson:"user_code"`
}

// ApplyIndexes creates the indexes on the users collection. Does nothing if
// they already exist. Mongo always indexes _id by itself.
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// Exact lookups, and stops two users from having the same name
		{
			Keys:    bson.D{{Key: "username", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// User codes are also unique
		{
			Keys:    bson.D{{Key: "user_code", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// Username searches with $text. Only matches whole words. Language is
		// none because names shouldn't be stemmed or skipped as stop words.
		{
			Keys:    bson.D{{Key: "username", Value: "text"}},
			Options: options.Index().SetDefaultLanguage("none"),
		},
	})
	if err != nil {
		log.Error("Unable to apply indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
