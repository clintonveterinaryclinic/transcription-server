package microphone

import (
	"context"

	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where microphone servers are stored, with their microphones
const Collection = "microphone_servers"

// Microphone is one that is plugged into a microphone server
type Microphone struct {
	// Sent by the microphone server, which makes it from the port. Only unique
	// within that server.
	UUID uuid.UUID `bson:"microphone_uuid"`

	// Filesystem port it's plugged into, for example pci-0000:00:14.0-usb-0:2:1.0
	Port string `bson:"port"`

	// Human readable name from the sound card, for example Blue Yeti. Not unique,
	// two of the same microphone have the same name.
	Name string `bson:"name"`
}

// DBMicrophoneServer is how microphone servers are represented in the database.
// All fields are mutable unless marked otherwise.
type DBMicrophoneServer struct {
	// UUID of the microphone server, generated when it's added. Immutable
	UUID uuid.UUID `bson:"_id"`

	// Human readable name. Unique
	Name string `bson:"name"`

	// Where to connect to it, with http or https, the hostname or IP address, and
	// the port. For example https://microphones.local:50051. Unique
	URL string `bson:"url"`

	// The ones that were available the last time the microphone server sent them.
	// Replaced as a whole, so an unplugged one isn't in here, even if a room uses it.
	Microphones []Microphone `bson:"microphones"`
}

// ToProto converts the microphone server to what we send to clients.
func (m *DBMicrophoneServer) ToProto() *genmicrophone.MicrophoneServer {
	converted := &genmicrophone.MicrophoneServer{
		Uuid: m.UUID.String(),
		Name: m.Name,
		Url:  m.URL,
	}
	for _, microphone := range m.Microphones {
		converted.Microphones = append(converted.Microphones, microphone.ToProto())
	}
	return converted
}

// ToProto converts the microphone to what we send to clients.
func (m *Microphone) ToProto() *genmicrophone.Microphone {
	return &genmicrophone.Microphone{
		Uuid: m.UUID.String(),
		Port: m.Port,
		Name: m.Name,
	}
}

// ApplyIndexes creates the indexes on the microphone servers collection. Does
// nothing if they already exist. Mongo always indexes _id by itself.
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
		{
			Keys:    bson.D{{Key: "url", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
	})
	if err != nil {
		log.Error("Unable to apply microphone server indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
