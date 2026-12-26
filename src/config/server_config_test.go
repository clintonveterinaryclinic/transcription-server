package config

import (
	"math"
	"strings"
	"testing"
)

// valid is a config without problems
func valid() ServerConfig {
	return ServerConfig{
		ServerPort: 50051, PasswordHashCost: 10, MongoPingTimeoutSeconds: 10,
		UsernameMinLen: 3, UsernameMaxLen: 32, FirstNameMinLen: 1, FirstNameMaxLen: 32,
		LastNameMinLen: 1, LastNameMaxLen: 32, AliasMinLen: 1, AliasMaxLen: 32,
		PasswordMinLen: 8, PasswordMaxLen: 72, RoomNameMinLen: 1, RoomNameMaxLen: 1,
		MicrophoneServerNameMinLen: 1, MicrophoneServerNameMaxLen: 1,
		UserCodeMin: 1, UserCodeMax: math.MaxInt32,
		UserSearchMaxResults: 50, UserSearchMaxLen: 100,
		ChatMessageMaxLen: 4000, LLMContextMaxLen: 2000,
		TreeNameMaxLen: 64, TreeDescriptionMaxLen: 500, TreeQuestionMaxLen: 200, MaxSessions: 5, MaxPasswordAttempts: 5,
		SessionTokenLen: 21, SessionLengthSeconds: 604800, WatchSessionsPollingPeriodS: 1, MaxOpenStreams: 500,
		AIURL: "http://127.0.0.1:50051", MaxRecordings: 4,
		MaxAPIKeys: 5, APIKeyLen: 72, APIKeyNameMinLen: 1, APIKeyNameMaxLen: 64, APIKeyDescriptionMaxLen: 500,
		HTTPPort: 8080, WebhookURL: "http://localhost:8084",
	}
}

// TestGetProblems checks that every setting that doesn't work is refused by name
//
// # Parameters
//
//   - t:
func TestGetProblems(t *testing.T) {
	config := valid()
	if problems := config.getProblems(); len(problems) > 0 {
		t.Errorf("valid config: got %q", problems)
	}

	for want, change := range map[string]func(*ServerConfig){
		"SERVER_GRPC_PORT is 0":                func(c *ServerConfig) { c.ServerPort = 0 },
		"SERVER_GRPC_PORT is 65536":            func(c *ServerConfig) { c.ServerPort = 65536 },
		"SERVER_HTTP_PORT is 0":                func(c *ServerConfig) { c.HTTPPort = 0 },
		"WEBHOOK_URL must":                     func(c *ServerConfig) { c.WebhookURL = "localhost:8084" },
		"SERVER_PASSWORD_COST is 3":            func(c *ServerConfig) { c.PasswordHashCost = 3 },
		"SERVER_PASSWORD_COST is 32":           func(c *ServerConfig) { c.PasswordHashCost = 32 },
		"MONGO_PING_TIMEOUT_SECONDS is 0":      func(c *ServerConfig) { c.MongoPingTimeoutSeconds = 0 },
		"USERNAME_MIN_LEN is 0":                func(c *ServerConfig) { c.UsernameMinLen = 0 },
		"USERNAME_MAX_LEN is 2":                func(c *ServerConfig) { c.UsernameMaxLen = 2 },
		"FIRSTNAME_MAX_LEN is 0":               func(c *ServerConfig) { c.FirstNameMaxLen = 0 },
		"LASTNAME_MAX_LEN is -1":               func(c *ServerConfig) { c.LastNameMaxLen = -1 },
		"ALIAS_MIN_LEN is -1":                  func(c *ServerConfig) { c.AliasMinLen = -1 },
		"PASSWORD_MAX_LEN is 73":               func(c *ServerConfig) { c.PasswordMaxLen = 73 },
		"PASSWORD_MAX_LEN is 7":                func(c *ServerConfig) { c.PasswordMaxLen = 7 },
		"ROOM_NAME_MAX_LEN is 0":               func(c *ServerConfig) { c.RoomNameMaxLen = 0 },
		"MICROPHONE_SERVER_NAME_MAX_LEN is 0":  func(c *ServerConfig) { c.MicrophoneServerNameMaxLen = 0 },
		"USER_CODE_MIN is 0":                   func(c *ServerConfig) { c.UserCodeMin = 0 },
		"USER_CODE_MAX is 2147483648":          func(c *ServerConfig) { c.UserCodeMax = math.MaxInt32 + 1 },
		"USER_SEARCH_MAX_RESULTS is 0":         func(c *ServerConfig) { c.UserSearchMaxResults = 0 },
		"USER_SEARCH_MAX_LEN is 0":             func(c *ServerConfig) { c.UserSearchMaxLen = 0 },
		"MAX_SESSIONS is 0":                    func(c *ServerConfig) { c.MaxSessions = 0 },
		"MAX_PASSWORD_ATTEMPTS is 0":           func(c *ServerConfig) { c.MaxPasswordAttempts = 0 },
		"SESSION_TOKEN_LEN is -1":              func(c *ServerConfig) { c.SessionTokenLen = -1 },
		"SESSION_TOKEN_LEN is 20":              func(c *ServerConfig) { c.SessionTokenLen = 20 },
		"SESSION_LENGTH_SECONDS is 0":          func(c *ServerConfig) { c.SessionLengthSeconds = 0 },
		"SESSION_LENGTH_SECONDS is 9":          func(c *ServerConfig) { c.SessionLengthSeconds = math.MaxInt64 },
		"WATCH_SESSIONS_POLLING_PERIOD_S is 0": func(c *ServerConfig) { c.WatchSessionsPollingPeriodS = 0 },
		"MAX_API_KEYS is 0":                    func(c *ServerConfig) { c.MaxAPIKeys = 0 },
		"MAX_API_KEYS is 101":                  func(c *ServerConfig) { c.MaxAPIKeys = 101 },
		"API_KEY_LEN is 21":                    func(c *ServerConfig) { c.APIKeyLen = 21 },
		"API_KEY_LEN is 73":                    func(c *ServerConfig) { c.APIKeyLen = 73 },
		"API_KEY_NAME_MIN_LEN is 0":            func(c *ServerConfig) { c.APIKeyNameMinLen = 0 },
		"API_KEY_NAME_MAX_LEN is 0":            func(c *ServerConfig) { c.APIKeyNameMaxLen = 0 },
		"API_KEY_DESCRIPTION_MAX_LEN is 1001":  func(c *ServerConfig) { c.APIKeyDescriptionMaxLen = 1001 },
		"CHAT_MESSAGE_MAX_LEN is 0":            func(c *ServerConfig) { c.ChatMessageMaxLen = 0 },
		"LLM_CONTEXT_MAX_LEN is 100001":        func(c *ServerConfig) { c.LLMContextMaxLen = 100_001 },
		"TREE_NAME_MAX_LEN is 0":               func(c *ServerConfig) { c.TreeNameMaxLen = 0 },
		"TREE_DESCRIPTION_MAX_LEN is 0":        func(c *ServerConfig) { c.TreeDescriptionMaxLen = 0 },
		"TREE_QUESTION_MAX_LEN is 1001":        func(c *ServerConfig) { c.TreeQuestionMaxLen = 1001 },
		"MAX_RECORDINGS is 0":                  func(c *ServerConfig) { c.MaxRecordings = 0 },
		"MAX_RECORDINGS is 21":                 func(c *ServerConfig) { c.MaxRecordings = 21 },
		"MAX_OPEN_STREAMS is 0":                func(c *ServerConfig) { c.MaxOpenStreams = 0 },
		"MAX_OPEN_STREAMS is 10001":            func(c *ServerConfig) { c.MaxOpenStreams = 10001 },
		"MAX_OPEN_STREAMS is 9223372036854775": func(c *ServerConfig) { c.MaxOpenStreams = math.MaxInt },
	} {
		config := valid()
		change(&config)
		if problems := config.getProblems(); len(problems) != 1 || !strings.HasPrefix(problems[0], want) {
			t.Errorf("got %q, want only %q", problems, want)
		}
	}

	// All of them at once
	if problems := (&ServerConfig{}).getProblems(); len(problems) < 20 {
		t.Errorf("empty config: only got %q", problems)
	}
}
