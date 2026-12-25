package room

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where rooms are stored
const Collection = "rooms"

// Microphone is which microphone a room uses. Needs both, because the UUID of a
// microphone is only unique within its server.
type Microphone struct {
	// UUID of a microphone.DBMicrophoneServer
	ServerUUID uuid.UUID `bson:"microphone_server_uuid"`

	// UUID of one of its microphones. It may be unplugged.
	UUID uuid.UUID `bson:"microphone_uuid"`
}

// DBRoom is how rooms are represented in the database. All fields are mutable
// unless marked otherwise.
type DBRoom struct {
	// UUID of the room, generated when it's added. Immutable
	UUID uuid.UUID `bson:"_id"`

	// Human readable name. Unique
	Name string `bson:"name"`

	// The microphone in this room. Nil if it doesn't have one yet. A microphone
	// can only be in one room.
	Microphone *Microphone `bson:"microphone"`
}

// Update is a change to a room. Trim the name first.
type Update struct {
	// Nil leaves it as it is
	Name *string

	// If the microphone is changed to the one below, or removed if that's nil
	ChangeMicrophone bool
	Microphone       *Microphone
}

// GetProblems checks that the name is within its bounds, if it will be changed.
// Doesn't check if the microphone exists.
func (u *Update) GetProblems(cfg *config.ServerConfig) []*genutil.Problem {
	if u.Name == nil {
		return nil
	}
	if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_NAME, *u.Name, cfg.RoomNameMaxLen, cfg.RoomNameMinLen, true); problem != nil {
		return []*genutil.Problem{problem}
	}
	return nil
}

// ToProto converts the room to what we send to clients.
func (r *DBRoom) ToProto() *genroom.Room {
	converted := &genroom.Room{
		Uuid: r.UUID.String(),
		Name: r.Name,
	}
	if r.Microphone != nil {
		converted.Microphone = &genroom.RoomMicrophone{
			MicrophoneServerUuid: r.Microphone.ServerUUID.String(),
			MicrophoneUuid:       r.Microphone.UUID.String(),
		}
	}
	return converted
}

// ApplyIndexes creates the indexes on the rooms collection. Does nothing if they
// already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "name", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// A microphone can only be in one room. Only covers rooms that have one,
		// otherwise two rooms without a microphone would count as duplicates.
		{
			Keys: bson.D{
				{Key: "microphone.microphone_server_uuid", Value: 1},
				{Key: "microphone.microphone_uuid", Value: 1},
			},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(
				bson.D{{Key: "microphone.microphone_uuid", Value: bson.D{{Key: "$exists", Value: true}}}}),
		},
	})
	if err != nil {
		log.Error("Unable to apply room indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
