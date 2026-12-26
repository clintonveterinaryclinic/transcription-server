package config

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sync"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"golang.org/x/crypto/bcrypt"
)

type ServerConfig struct {
	ServerIP   *string `env:"SERVER_GRPC_IP"`
	ServerPort int     `env:"SERVER_GRPC_PORT,required"`

	// The HTTP server, for webhooks
	HTTPIP   *string `env:"SERVER_HTTP_IP"`
	HTTPPort int     `env:"SERVER_HTTP_PORT,required"`

	// Where other programs reach the HTTP server, like https://transcription.example.com.
	// The URLs of webhooks start with this.
	WebhookURL string `env:"WEBHOOK_URL,required"`

	// Where transcription-ai is, like http://10.0.0.6:50051
	AIURL string `env:"AI_URL,required"`

	// Max number of rooms that can be recorded at once, also while they are paused
	MaxRecordings int `env:"MAX_RECORDINGS,required"`

	// bcrypt cost for encryption
	PasswordHashCost int `env:"SERVER_PASSWORD_COST,required"`

	// Mongo config. A replica set is required because we use change streams.
	MongoHosts              []string `env:"MONGO_REPLICA_URIS,required"`
	MongoReplicaSet         string   `env:"MONGO_REPLICA_SET,required"`
	MongoDB                 string   `env:"MONGO_DB,required"`
	MongoUsername           string   `env:"MONGO_USERNAME,required"`
	MongoPassword           string   `env:"MONGO_PASSWORD,required" json:"-"` // kept out of the logs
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

	MicrophoneServerNameMinLen int `env:"MICROPHONE_SERVER_NAME_MIN_LEN,required"`
	MicrophoneServerNameMaxLen int `env:"MICROPHONE_SERVER_NAME_MAX_LEN,required"`

	// A message in a chat, and what users tell the AI about themselves
	ChatMessageMaxLen int `env:"CHAT_MESSAGE_MAX_LEN,required"`
	LLMContextMaxLen  int `env:"LLM_CONTEXT_MAX_LEN,required"`

	// Question trees. Options are as long as questions.
	TreeNameMaxLen        int `env:"TREE_NAME_MAX_LEN,required"`
	TreeDescriptionMaxLen int `env:"TREE_DESCRIPTION_MAX_LEN,required"`
	TreeQuestionMaxLen    int `env:"TREE_QUESTION_MAX_LEN,required"`

	// Numbers
	UserCodeMin int `env:"USER_CODE_MIN,required"`
	UserCodeMax int `env:"USER_CODE_MAX,required"` // sent as an int32

	// Max number of users returned by a search
	UserSearchMaxResults int64 `env:"USER_SEARCH_MAX_RESULTS,required"`

	// Longest search that is allowed, every word in it takes extra work
	UserSearchMaxLen int `env:"USER_SEARCH_MAX_LEN,required"`

	// Max number of sessions a user can have at once
	MaxSessions int `env:"MAX_SESSIONS,required"`

	// Wrong passwords in a row before a user is locked out, until an admin resets it
	MaxPasswordAttempts int `env:"MAX_PASSWORD_ATTEMPTS,required"`

	// Length of session tokens in characters, see util.MakeRandomString
	SessionTokenLen int `env:"SESSION_TOKEN_LEN,required"`

	// How long a session lasts after logging in
	SessionLengthSeconds int64 `env:"SESSION_LENGTH_SECONDS,required"`

	// Max number of API keys a user can have at once, also counting paused and expired ones
	MaxAPIKeys int `env:"MAX_API_KEYS,required"`

	// Length of the secret part of API keys in characters, see util.MakeRandomAlphanumeric
	APIKeyLen int `env:"API_KEY_LEN,required"`

	APIKeyNameMinLen        int `env:"API_KEY_NAME_MIN_LEN,required"`
	APIKeyNameMaxLen        int `env:"API_KEY_NAME_MAX_LEN,required"`
	APIKeyDescriptionMaxLen int `env:"API_KEY_DESCRIPTION_MAX_LEN,required"`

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

		if problems := server_config.getProblems(); len(problems) > 0 {
			log.Error("The server config has settings that aren't allowed:")
			for _, problem := range problems {
				log.Error("%s", problem)
			}
			log.Abort("Fix them and start the server again.")
		}
	})

	return &server_config
}

// Shortest session token that can't be guessed, 128 bits with the characters of
// util.MakeRandomString
const minSessionTokenLen = 21

// Clients send the token with every request, so keep it small
const maxSessionTokenLen = 1024

// Shortest secret of an API key that can't be guessed, 128 bits with the characters of
// util.MakeRandomAlphanumeric
const minAPIKeyLen = 22

// They are saved inside of their user, who is read for every request
const maxAPIKeys = 100

// Characters. See maxAPIKeys.
const maxAPIKeyText = 1000

// Every stream needs a connection to MongoDB, and the driver reserves memory for all
// of them when it starts
const maxOpenStreams = 10_000

// Each one is a stream of audio, and a microphone server allows 20
const maxRecordings = 20

// Characters. The AI can't read much more, and a chat has to fit in one document.
const maxChatText = 100_000

// Characters. A whole tree has to fit in one document, and in one message.
const maxTreeText = 1000

// More doesn't fit in a time.Duration
const maxSeconds = int64(math.MaxInt64 / time.Second)

// getProblems checks that every number is in a range that works. Without this,
// the server would start and then fail, or refuse everyone.
//
// # Returns
//
//   - []string: Every problem. Empty if there are none.
func (c *ServerConfig) getProblems() []string {
	var problems []string
	check := func(name string, value, minimum, maximum int64) {
		if value < minimum || value > maximum {
			if maximum == math.MaxInt64 {
				problems = append(problems, fmt.Sprintf("%s is %d, but must be at least %d", name, value, minimum))
			} else {
				problems = append(problems, fmt.Sprintf("%s is %d, but must be from %d to %d", name, value, minimum, maximum))
			}
		}
	}
	// The min has to be at least 1, and the max can't be lower than the min
	checkRange := func(name string, minimum, maximum int, highest int64) {
		check(name+"_MIN", int64(minimum), 1, highest)
		check(name+"_MAX", int64(maximum), max(int64(minimum), 1), highest)
	}
	checkLen := func(name string, minimum, maximum int, highest int64) {
		check(name+"_MIN_LEN", int64(minimum), 1, highest)
		check(name+"_MAX_LEN", int64(maximum), max(int64(minimum), 1), highest)
	}
	const unlimited = math.MaxInt64

	check("SERVER_GRPC_PORT", int64(c.ServerPort), 1, math.MaxUint16)
	check("SERVER_HTTP_PORT", int64(c.HTTPPort), 1, math.MaxUint16)
	if parsed, err := url.Parse(c.WebhookURL); err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		problems = append(problems, "WEBHOOK_URL must be a URL that starts with http:// or https://")
	}
	check("SERVER_PASSWORD_COST", int64(c.PasswordHashCost), int64(bcrypt.MinCost), int64(bcrypt.MaxCost))
	check("MONGO_PING_TIMEOUT_SECONDS", int64(c.MongoPingTimeoutSeconds), 1, maxSeconds)

	checkLen("USERNAME", c.UsernameMinLen, c.UsernameMaxLen, unlimited)
	checkLen("FIRSTNAME", c.FirstNameMinLen, c.FirstNameMaxLen, unlimited)
	checkLen("LASTNAME", c.LastNameMinLen, c.LastNameMaxLen, unlimited)
	checkLen("ALIAS", c.AliasMinLen, c.AliasMaxLen, unlimited)
	checkLen("PASSWORD", c.PasswordMinLen, c.PasswordMaxLen, 72) // bcrypt can't do more
	checkLen("ROOM_NAME", c.RoomNameMinLen, c.RoomNameMaxLen, unlimited)
	checkLen("MICROPHONE_SERVER_NAME", c.MicrophoneServerNameMinLen, c.MicrophoneServerNameMaxLen, unlimited)
	checkRange("USER_CODE", c.UserCodeMin, c.UserCodeMax, math.MaxInt32)

	check("CHAT_MESSAGE_MAX_LEN", int64(c.ChatMessageMaxLen), 1, maxChatText)
	check("LLM_CONTEXT_MAX_LEN", int64(c.LLMContextMaxLen), 1, maxChatText)
	check("TREE_NAME_MAX_LEN", int64(c.TreeNameMaxLen), 1, maxTreeText)
	check("TREE_DESCRIPTION_MAX_LEN", int64(c.TreeDescriptionMaxLen), 1, maxTreeText)
	check("TREE_QUESTION_MAX_LEN", int64(c.TreeQuestionMaxLen), 1, maxTreeText)
	check("USER_SEARCH_MAX_RESULTS", c.UserSearchMaxResults, 1, unlimited)
	check("USER_SEARCH_MAX_LEN", int64(c.UserSearchMaxLen), 1, unlimited)
	check("MAX_SESSIONS", int64(c.MaxSessions), 1, unlimited)
	check("MAX_PASSWORD_ATTEMPTS", int64(c.MaxPasswordAttempts), 1, unlimited)
	check("SESSION_TOKEN_LEN", int64(c.SessionTokenLen), minSessionTokenLen, maxSessionTokenLen)
	check("SESSION_LENGTH_SECONDS", c.SessionLengthSeconds, 1, maxSeconds)
	check("MAX_API_KEYS", int64(c.MaxAPIKeys), 1, maxAPIKeys)
	check("API_KEY_LEN", int64(c.APIKeyLen), minAPIKeyLen, 72) // bcrypt can't do more
	checkLen("API_KEY_NAME", c.APIKeyNameMinLen, c.APIKeyNameMaxLen, maxAPIKeyText)
	check("API_KEY_DESCRIPTION_MAX_LEN", int64(c.APIKeyDescriptionMaxLen), 1, maxAPIKeyText)
	check("WATCH_SESSIONS_POLLING_PERIOD_S", int64(c.WatchSessionsPollingPeriodS), 1, maxSeconds)
	check("MAX_RECORDINGS", int64(c.MaxRecordings), 1, maxRecordings)
	check("MAX_OPEN_STREAMS", int64(c.MaxOpenStreams), 1, maxOpenStreams)
	return problems
}
