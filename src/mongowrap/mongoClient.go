package mongowrap

import (
	"context"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// Connections for everything that isn't a stream. The same as the driver's default.
const requestConnections = 100

// GetClient connects to MongoDB and checks that the primary is reachable.
// Aborts the program if it isn't. The caller disconnects the client.
//
// # Parameters
//
//   - config:
//   - registry:
//
// # Returns
//
//   - *mongo.Client:
func GetClient(config *config.ServerConfig, registry *bson.Registry) *mongo.Client {
	log.Info("Connecting to MongoDB at %v (replica set '%s', database '%s')...",
		config.MongoHosts, config.MongoReplicaSet, config.MongoDB)

	// Credential instead of a connection string, so special characters in the
	// password don't need URL-encoding
	client, err := mongo.Connect(options.Client().
		SetHosts(config.MongoHosts).
		SetReplicaSet(config.MongoReplicaSet).
		SetDirect(config.MongoDirect).
		SetRegistry(registry).
		// A change stream keeps a connection busy the whole time it's open, so
		// have enough that streams can't slow down the other requests
		SetMaxPoolSize(uint64(config.MaxOpenStreams + requestConnections)).
		SetAuth(options.Credential{
			Username:   config.MongoUsername,
			Password:   config.MongoPassword,
			AuthSource: "admin",
		}))
	if err != nil {
		log.Error("Unable to create MongoDB client:")
		log.Abort("%v", err)
	}

	// Don't continue until we connect to mongo
	BlockUntilConnected(client, config)

	log.Info("Connected to MongoDB")
	return client
}

// PingMongo
//
// # Parameters
//
//   - client:
//   - config:
//
// # Returns
//
//   - bool:
func PingMongo(client *mongo.Client, config *config.ServerConfig) bool {

	// Connect doesn't wait for the server, so ping to find problems now
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(config.MongoPingTimeoutSeconds)*time.Second)
	defer cancel()
	if err := client.Ping(ctx, readpref.Primary()); err != nil {
		log.Warn("Unable to connect to mongodb at %v", config.MongoHosts)
		log.Warn("%v", err)
		return false
	}
	return true
}

// BlockUntilConnected
//
// # Parameters
//
//   - client:
//   - config:
func BlockUntilConnected(client *mongo.Client, config *config.ServerConfig) {
	for !PingMongo(client, config) {
		log.Error("Unable to connect to mongo at %q", config.MongoHosts)
		log.Error("Retrying in 5 seconds...")
		time.Sleep(time.Duration(5) * time.Second)
	}
}
