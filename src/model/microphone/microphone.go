package microphone

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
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

	// What is done to its audio. Nil if the microphone server doesn't support it.
	Settings *Settings `bson:"settings"`
}

// Settings is what is done to the audio of a microphone before it's used. The
// microphone server is where they are really saved, this is what it sent last.
type Settings struct {
	// How much louder to make it, in decibels. Negative makes it quieter.
	GainDB float64 `bson:"gain_db"`

	// Removes everything lower than this, in hertz. 0 if it's off.
	HighPassHz int32 `bson:"high_pass_hz"`

	// Removes everything higher than this, in hertz. 0 if it's off.
	LowPassHz int32 `bson:"low_pass_hz"`
}

// DBMicrophoneServer is how microphone servers are represented in the database.
// All fields are mutable unless marked otherwise.
type DBMicrophoneServer struct {
	// UUID of the microphone server, generated when it's added. Immutable
	UUID uuid.UUID `bson:"_id"`

	// Human readable name. Unique
	Name string `bson:"name"`

	// Where to connect to it, with http or https, the hostname or IP address, and
	// the port. For example https://microphones.local:50051. Unique, see NormalizeURL
	URL string `bson:"url"`

	// The ones that were available the last time the microphone server sent them.
	// Replaced as a whole, so an unplugged one isn't in here, even if a room uses it.
	Microphones []Microphone `bson:"microphones"`

	// If we are connected to it, see the microphoneclient package. May still be true
	// for a few seconds after this server restarts.
	Online bool `bson:"online"`
}

// Update is a change to a microphone server. Trim the name and normalize the URL
// first.
type Update struct {
	// Nil leaves it as it is
	Name *string
	URL  *string
}

// GetProblems checks that the name is within its bounds, if it will be changed.
// The URL is checked by NormalizeURL.
func (u *Update) GetProblems(cfg *config.ServerConfig) []*genutil.Problem {
	if u.Name == nil {
		return nil
	}
	if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_NAME, *u.Name, cfg.MicrophoneServerNameMaxLen, cfg.MicrophoneServerNameMinLen, true); problem != nil {
		return []*genutil.Problem{problem}
	}
	return nil
}

// ToProto converts the microphone server to what we send to clients.
func (m *DBMicrophoneServer) ToProto() *genmicrophone.MicrophoneServer {
	converted := &genmicrophone.MicrophoneServer{
		Uuid: m.UUID.String(),
		Name: m.Name,
		Url:  m.URL,

		Online: m.Online,
	}
	for _, microphone := range m.Microphones {
		converted.Microphones = append(converted.Microphones, microphone.ToProto())
	}
	return converted
}

// ToProto converts the microphone to what we send to clients.
func (m *Microphone) ToProto() *genmicrophone.Microphone {
	converted := &genmicrophone.Microphone{
		Uuid: m.UUID.String(),
		Port: m.Port,
		Name: m.Name,
	}
	if m.Settings != nil {
		converted.Settings = &genmicrophone.MicrophoneSettings{
			GainDb:     m.Settings.GainDB,
			HighPassHz: m.Settings.HighPassHz,
			LowPassHz:  m.Settings.LowPassHz,
		}
	}
	return converted
}

// FromProto converts a microphone that a microphone server sent.
//
// # Parameters
//
//   - sent:
//
// # Returns
//
//   - Microphone:
//   - error: If its UUID isn't valid
func FromProto(sent *genmicrophone.Microphone) (Microphone, error) {
	parsed, err := uuid.Parse(sent.GetUuid())
	if err != nil {
		return Microphone{}, err
	}
	converted := Microphone{UUID: parsed, Port: sent.GetPort(), Name: sent.GetName()}
	if settings := sent.GetSettings(); settings != nil {
		converted.Settings = &Settings{
			GainDB:     settings.GetGainDb(),
			HighPassHz: settings.GetHighPassHz(),
			LowPassHz:  settings.GetLowPassHz(),
		}
	}
	return converted, nil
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
