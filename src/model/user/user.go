package user

import (
	"context"
	"strings"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where users are stored
const Collection = "users"

// How users are represented in the database. All fields are mutable unless
// marked otherwise.
type DBUser struct {
	// UUID of the user, generated when the user registers. Immutable
	UUID uuid.UUID `bson:"_id"`

	// Used for logging in. Unique, and always stored normalized, see
	// NormalizeUsername.
	Username string `bson:"username"`

	// First name of the user.
	FirstName string `bson:"first_name"`

	// Last name of the user.
	LastName string `bson:"last_name"`

	// An optional alias for the user, for example jon instead of jonathan.
	Alias *string `bson:"alias"`

	// The hashed password of the user.
	HashedPassword string `bson:"hashed_password"`

	// The privilege level of the user.
	// Stored as its name: GUEST, STAFF, DOCTOR, or ADMIN.
	Privileges genuser.Privileges `bson:"privileges"`

	// Optional numerical code for the user, for example a doctor code.
	UserCode *int `bson:"user_code"`

	// Internal string that is used when searching for users.
	// All the searchable fields concatenated together.
	// Not directly editable by users, but is automatically updated when any of the searchable items above are changed.
	Searchable string `bson:"searchable"`

	// State the user is in. Stored as its name: PENDING_APPROVAL, ACTIVE, or DELETED.
	State genuser.State `bson:"state"`
}

// NormalizeUsername is the form usernames are stored and looked up in, so Neo
// and neo are the same user.
//
// # Parameters
//
//   - username:
//
// # Returns
//
//   - string:
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// ApplyIndexes creates the indexes on the users collection. Does nothing if
// they already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// Usernames are unique
		{
			Keys:    bson.D{{Key: "username", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// User codes are unique. Only covers users that have one, otherwise two
		// users without a code would count as duplicates.
		{
			Keys: bson.D{{Key: "user_code", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(
				bson.D{{Key: "user_code", Value: bson.D{{Key: "$type", Value: "number"}}}}),
		},
		// Index on user states
		{
			Keys:    bson.D{{Key: "state", Value: 1}},
			Options: options.Index(),
		},
	})
	if err != nil {
		log.Error("Unable to apply indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
