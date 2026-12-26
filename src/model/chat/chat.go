package chat

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
)

// Collection is where chats are stored
const Collection = "conversations"

// Chunk is a part of the conversation
type Chunk struct {
	Actor genchat.Actor `bson:"actor"`

	Text string `bson:"text"`

	// Unix timestamp in seconds
	Time int64 `bson:"time"`
}

// DBChat is how chats are represented in the database. All fields are immutable unless
// marked otherwise.
type DBChat struct {
	// Generated when it's started
	UUID uuid.UUID `bson:"_id"`

	// The owner. The username is copied, it's unique and never changes.
	UserUUID uuid.UUID `bson:"user_uuid"`
	Username string    `bson:"username"`

	// The transcription it's about, and a copy of the name of its room
	TranscriptionUUID uuid.UUID `bson:"transcription_uuid"`
	RoomName          string    `bson:"room_name"`

	// The start of the first message, to recognize it in a list
	Title string `bson:"title"`

	// Unix timestamps in seconds. Updated is when the last message or answer was added,
	// and is mutable.
	Created int64 `bson:"created"`
	Updated int64 `bson:"updated"`

	// Mutable
	State genchat.ChatState `bson:"state"`

	// How many times the AI was asked for an answer. An answer is only saved if this is
	// still the same, so there is never more than one for a message. Mutable
	Turn int64 `bson:"turn"`

	// Why there is no answer to the last message. Safe to send to clients. Nil if nothing
	// is wrong. Mutable
	Problem *string `bson:"problem"`

	// Only added to. Starts with what the AI knows. Left out by everything that doesn't
	// need the text. Mutable
	Chunks []Chunk `bson:"chunks"`
}

// ToProto converts it to what we send to clients. Without the text.
func (c *DBChat) ToProto() *genchat.Chat {
	return &genchat.Chat{
		Uuid:              c.UUID.String(),
		UserUuid:          c.UserUUID.String(),
		Username:          c.Username,
		TranscriptionUuid: c.TranscriptionUUID.String(),
		RoomName:          c.RoomName,
		Created:           c.Created,
		Updated:           c.Updated,
		State:             c.State,
		Problem:           c.Problem,
		Title:             c.Title,
	}
}

// ToProto converts it to what we send to clients, and to transcription-ai.
func (c *Chunk) ToProto() *genchat.ChatChunk {
	return &genchat.ChatChunk{Actor: c.Actor, Text: c.Text, Time: c.Time}
}

// ApplyIndexes creates the indexes on the conversations collection. Does nothing if they
// already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	newest := bson.D{{Key: "updated", Value: -1}, {Key: "_id", Value: -1}}
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// To get the newest ones of a user, of everyone, and about a transcription
		{Keys: append(bson.D{{Key: "user_uuid", Value: 1}}, newest...)},
		{Keys: newest},
		{Keys: append(bson.D{{Key: "transcription_uuid", Value: 1}}, newest...)},
		// To get the ones that need an answer
		{
			Keys: bson.D{{Key: "state", Value: 1}},
			Options: options.Index().SetPartialFilterExpression(
				bson.D{{Key: "state", Value: genchat.ChatState_ANSWERING}}),
		},
	})
	if err != nil {
		log.Error("Unable to apply chat indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
