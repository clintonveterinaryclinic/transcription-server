package transcription

import (
	"cmp"
	"context"
	"slices"

	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where transcriptions are stored
const Collection = "transcriptions"

// ActiveStates are the states of a transcription that isn't stopped yet
var ActiveStates = []gentranscription.RecordingState{gentranscription.RecordingState_RECORDING, gentranscription.RecordingState_PAUSED}

// Chunk is a piece of the text, usually a sentence or a part of one
type Chunk struct {
	// When it was said, in milliseconds since the start. Pauses don't count.
	TimeDiffMs int64 `bson:"time_diff_ms"`

	Text string `bson:"text"`
}

// User is who started it, copied from the user. For a webhook, it only has a name.
type User struct {
	UUID uuid.UUID `bson:"user_uuid"`

	// Unique, and never changes
	Username string `bson:"username"`

	// Full name. The user can have another one by now.
	Name string `bson:"name"`
}

// DBTranscription is how transcriptions are represented in the database. The audio is
// never saved. All fields are immutable unless marked otherwise.
type DBTranscription struct {
	// Generated when it's started
	UUID uuid.UUID `bson:"_id"`

	// Human readable name of the room, copied when it's started. Rooms can be renamed,
	// and are deleted permanently.
	RoomName string `bson:"room_name"`

	// The room may be deleted by now
	RoomUUID uuid.UUID `bson:"room_uuid"`

	// The one that was in the room when it was started
	Microphone room.Microphone `bson:"microphone"`

	StartedBy User `bson:"started_by"`

	// Unix timestamps in seconds. Stopped is mutable, and nil until then.
	Started int64  `bson:"started"`
	Stopped *int64 `bson:"stopped"`

	// Mutable
	State gentranscription.RecordingState `bson:"state"`

	// How long it was recording before it was last resumed, in milliseconds. Pauses
	// don't count. Mutable
	LengthMs int64 `bson:"length_ms"`

	// Unix timestamp in milliseconds of when it was started or resumed. Nil if it isn't
	// recording. Mutable
	ResumedMs *int64 `bson:"resumed_ms"`

	// Why nothing is transcribed right now. Safe to send to clients. Nil if it works.
	// Mutable
	Problem *string `bson:"problem"`

	// Only added to, in the order they were transcribed. Left out by everything that
	// doesn't need the text. Mutable
	Chunks []Chunk `bson:"chunks"`
}

// ToProto converts it to what we send to clients. Without the text.
func (t *DBTranscription) ToProto() *gentranscription.Transcription {
	return &gentranscription.Transcription{
		Uuid:              t.UUID.String(),
		RoomUuid:          t.RoomUUID.String(),
		RoomName:          t.RoomName,
		State:             t.State,
		StartedBy:         t.StartedBy.Name,
		StartedByUsername: t.StartedBy.Username,
		Started:           t.Started,
		Stopped:           t.Stopped,
		LengthMs:          t.LengthMs,
		ResumedMs:         t.ResumedMs,
		Problem:           t.Problem,
	}
}

// ToProto converts it to what we send to clients.
func (c *Chunk) ToProto() *gentranscription.TranscriptionChunk {
	return &gentranscription.TranscriptionChunk{TimeDiffMs: c.TimeDiffMs, Text: c.Text}
}

// ApplyIndexes creates the indexes on the transcriptions collection. Does nothing if
// they already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// A room can only be recorded once at a time
		{
			Keys: bson.D{{Key: "room_uuid", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(
				bson.D{{Key: "state", Value: bson.D{{Key: "$in", Value: ActiveStates}}}}),
		},
		// To get the last one of every room
		{Keys: bson.D{{Key: "room_uuid", Value: 1}, {Key: "started", Value: -1}}},
		// To get the newest ones
		{Keys: bson.D{{Key: "started", Value: -1}, {Key: "_id", Value: -1}}},
	})
	if err != nil {
		log.Error("Unable to apply transcription indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}

// InOrder sorts them by when they were said, because they can be out of order around a
// pause. Doesn't change the original.
func InOrder(said []Chunk) []Chunk {
	return slices.SortedStableFunc(slices.Values(said), func(a, b Chunk) int { return cmp.Compare(a.TimeDiffMs, b.TimeDiffMs) })
}
