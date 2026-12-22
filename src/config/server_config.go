package config

import (
	"encoding/json"
	"sync"

	"github.com/caarlos0/env/v11"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
)

type ServerConfig struct {
	ServerIP   *string `env:"SERVER_GRPC_IP"`
	ServerPort int     `env:"SERVER_GRPC_PORT,required"`

	// Mongo config. A replica set is required because we use change streams.
	MongoHosts              []string `env:"MONGO_REPLICA_URIS,required"`
	MongoReplicaSet         string   `env:"MONGO_REPLICA_SET,required"`
	MongoDB                 string   `env:"MONGO_DB,required"`
	MongoUsername           string   `env:"MONGO_INITDB_ROOT_USERNAME,required"`
	MongoPassword           string   `env:"MONGO_INITDB_ROOT_PASSWORD,required" json:"-"` // kept out of the logs
	MongoPingTimeoutSeconds int      `env:"MONGO_PING_TIMEOUT_SECONDS,required"`
}

var server_config ServerConfig
var server_configOnce sync.Once

// GetServerConfig
//
// # Returns
//
//   - *ServerConfig:
func GetServerConfig() *ServerConfig {
	server_configOnce.Do(func() {
		log.Debug("Loading config from environment variables...")

		err := env.Parse(&server_config)
		if err != nil {
			log.Error("Unable to load server config from environment:")
			log.Abort("%v", err)
		}

		log.Debug("Done:")
		val, err := json.MarshalIndent(server_config, "", "\t")
		if err != nil {
			log.Abort("Problem encoding server config as a string")
		}

		log.Info("Config: %s", val)
	})

	return &server_config
}
