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

	// bcrypt cost for encryption
	PasswordHashCost int `env:"SERVER_PASSWORD_COST,required"`

	// Mongo config. A replica set is required because we use change streams.
	MongoHosts              []string `env:"MONGO_REPLICA_URIS,required"`
	MongoReplicaSet         string   `env:"MONGO_REPLICA_SET,required"`
	MongoDB                 string   `env:"MONGO_DB,required"`
	MongoUsername           string   `env:"MONGO_INITDB_ROOT_USERNAME,required"`
	MongoPassword           string   `env:"MONGO_INITDB_ROOT_PASSWORD,required" json:"-"` // kept out of the logs
	MongoPingTimeoutSeconds int      `env:"MONGO_PING_TIMEOUT_SECONDS,required"`

	// Only use the host in MongoHosts, instead of the ones the replica set says it
	// has. For development outside of Docker, where those can't be reached.
	MongoDirect bool `env:"MONGO_DIRECT"`

	// Made when the server starts if there are no admins, see service.MakeFirstAdmin
	FirstAdminUsername string `env:"FIRST_ADMIN_USERNAME"`
	FirstAdminPassword string `env:"FIRST_ADMIN_PASSWORD" json:"-"` // kept out of the logs

	// Input validation ranges, all inclusive.
	// String lengths
	UsernameMinLen  int `env:"USERNAME_MIN_LEN,required"`
	UsernameMaxLen  int `env:"USERNAME_MAX_LEN,required"`
	FirstNameMinLen int `env:"FIRSTNAME_MIN_LEN,required"`
	FirstNameMaxLen int `env:"FIRSTNAME_MAX_LEN,required"`
	LastNameMinLen  int `env:"LASTNAME_MIN_LEN,required"`
	LastNameMaxLen  int `env:"LASTNAME_MAX_LEN,required"`
	AliasMinLen     int `env:"ALIAS_MIN_LEN,required"`
	AliasMaxLen     int `env:"ALIAS_MAX_LEN,required"`
	PasswordMinLen  int `env:"PASSWORD_MIN_LEN,required"`
	PasswordMaxLen  int `env:"PASSWORD_MAX_LEN,required"` // bcrypt can't hash more than 72 bytes
	RoomNameMinLen  int `env:"ROOM_NAME_MIN_LEN,required"`
	RoomNameMaxLen  int `env:"ROOM_NAME_MAX_LEN,required"`

	// Numbers
	UserCodeMin int `env:"USER_CODE_MIN,required"`
	UserCodeMax int `env:"USER_CODE_MAX,required"` // sent as an int32

	// Max number of users returned by a search
	UserSearchMaxResults int64 `env:"USER_SEARCH_MAX_RESULTS,required"`

	// Max number of sessions a user can have at once
	MaxSessions int `env:"MAX_SESSIONS,required"`

	// Wrong passwords in a row before a user is locked out, until an admin resets it
	MaxPasswordAttempts int `env:"MAX_PASSWORD_ATTEMPTS,required"`

	// Length of session tokens in characters, see util.MakeRandomString
	SessionTokenLen int `env:"SESSION_TOKEN_LEN,required"`

	// How long a session lasts after logging in
	SessionLengthSeconds int64 `env:"SESSION_LENGTH_SECONDS,required"`

	// How often WatchSessions removes the expired sessions of the user
	WatchSessionsPollingPeriodS int `env:"WATCH_SESSIONS_POLLING_PERIOD_S,required"`

	// Max number of streams that can be open at once, from all users together.
	// Also sets the size of the MongoDB connection pool, see mongowrap.GetClient.
	MaxOpenStreams int `env:"MAX_OPEN_STREAMS,required"`
}

var server_config ServerConfig
var server_configOnce sync.Once

// GetServerConfig
//
// # Returns
//
//   - *ServerConfig: Load the server config from environment variables once into memory, then on all subsequent requests it returns the pointer. Should be fast.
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

		if server_config.PasswordHashCost < 4 || server_config.PasswordHashCost > 32 {
			log.Abort("Server password hash cost must be in the range [4 .. 32], per bcrypt.")
		}
		if server_config.MaxPasswordAttempts < 1 {
			log.Abort("MAX_PASSWORD_ATTEMPTS must be at least 1, otherwise nobody can log in.")
		}
		if server_config.WatchSessionsPollingPeriodS < 1 {
			log.Abort("WATCH_SESSIONS_POLLING_PERIOD_S must be at least 1.")
		}
		if server_config.MaxOpenStreams < 1 {
			log.Abort("MAX_OPEN_STREAMS must be at least 1.")
		}
	})

	return &server_config
}
