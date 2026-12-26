package user

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection is where users are stored
const Collection = "users"

type Session struct {
	// UUID of the session token
	UUID uuid.UUID `bson:"session_uuid"`

	// The hashes session token
	HashedSessionToken string `bson:"hashed_session_token"`

	// Expiration of the session, seconds since epoch
	Expiration int64 `bson:"expiration"`

	// Name of the device the session belongs to
	DeviceName string `bson:"device_name"`
}

// How users are represented in the database. All fields are mutable unless
// marked otherwise.
type DBUser struct {
	// UUID of the user, generated when the user registers. Immutable
	UUID uuid.UUID `bson:"_id"`

	// Used for logging in. Unique, and always stored normalized, see
	// NormalizeUsername.
	Username string `bson:"username"`

	// First name of the user.
	FirstName string `bson:"first_name"`

	// Last name of the user.
	LastName string `bson:"last_name"`

	// An optional alias for the user, for example jon instead of jonathan.
	Alias *string `bson:"alias"`

	// The hashed password of the user.
	HashedPassword string `bson:"hashed_password"`

	// Times someone tried to log in since the last time the password was right.
	// The user is locked out when it reaches MaxPasswordAttempts.
	PasswordAttempts int `bson:"password_attempts"`

	// The privilege level of the user.
	// Stored as its name: NONE, GUEST, STAFF, DOCTOR, ADMIN, or nil for users from before admins added them.
	Privileges *genuser.Privileges `bson:"privileges"`

	// Optional numerical code for the user, for example a doctor code.
	UserCode *int `bson:"user_code"`

	// What the AI should know about the user in a chat, written by themselves. Only for
	// them, so it isn't in ToProto. Empty if there isn't any.
	LLMContext string `bson:"llm_context"`

	// Internal string that is used when searching for users.
	// All the searchable fields concatenated together.
	// Not directly editable by users, but is automatically updated when any of the searchable items above are changed.
	Searchable string `bson:"searchable"`

	// State the user is in. Stored as its name: PENDING_APPROVAL, ACTIVE, DISABLED, or DELETED.
	State genuser.State `bson:"state"`

	// Sessions associated with the user
	Sessions []Session `bson:"sessions"`

	// API keys of the user, the oldest is first. Users from before API keys don't have it.
	APIKeys []APIKey `bson:"api_keys,omitempty"`
}

// NormalizeUsername is the form usernames are stored and looked up in, so Neo
// and neo are the same user.
//
// # Parameters
//
//   - username:
//
// # Returns
//
//   - string:
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// UpdateSearchable rebuilds Searchable from the username, names, alias, and user
// code. Lowercase, separated by spaces. Call it after changing any of them.
func (u *DBUser) UpdateSearchable() {
	fields := []string{u.Username, u.FirstName, u.LastName}
	if u.Alias != nil {
		fields = append(fields, *u.Alias)
	}
	if u.UserCode != nil {
		fields = append(fields, strconv.Itoa(*u.UserCode))
	}
	u.Searchable = strings.ToLower(strings.Join(fields, " "))
}

// DetailsUpdate is a change to the details of a user. Fields that are nil are
// left as they are. Trim them first. The username can't be changed.
type DetailsUpdate struct {
	FirstName *string
	LastName  *string

	// Blank removes the alias
	Alias *string

	// Blank removes it
	LLMContext *string
}

// GetProblems checks that the fields that will be changed are within their
// bounds. Nil if there are no problems.
func (d *DetailsUpdate) GetProblems(cfg *config.ServerConfig) *genutil.ProblemList {
	problems := genutil.ProblemList{}
	check := func(field genutil.Field, value *string, maxLen, minLen int, required bool) {
		if value == nil {
			return
		}
		if prb := util.GetNormalFieldStrRangeProblem(field, *value, maxLen, minLen, required); prb != nil {
			problems.Problems = append(problems.Problems, prb)
		}
	}
	check(genutil.Field_FIRST_NAME, d.FirstName, cfg.FirstNameMaxLen, cfg.FirstNameMinLen, true)
	check(genutil.Field_LAST_NAME, d.LastName, cfg.LastNameMaxLen, cfg.LastNameMinLen, true)
	check(genutil.Field_ALIAS, d.Alias, cfg.AliasMaxLen, cfg.AliasMinLen, false)
	check(genutil.Field_LLM_CONTEXT, d.LLMContext, cfg.LLMContextMaxLen, 1, false)

	if len(problems.Problems) == 0 {
		return nil
	}
	return &problems
}

// FindSession finds the session with this token.
//
// # Parameters
//
//   - hashedSessionToken:
//
// # Returns
//
//   - *Session: Nil if the user doesn't have it. May be expired, see Session.IsExpired.
func (u *DBUser) FindSession(hashedSessionToken string) *Session {
	for i := range u.Sessions {
		if u.Sessions[i].HashedSessionToken == hashedSessionToken {
			return &u.Sessions[i]
		}
	}
	return nil
}

// IsExpired is if the session can't be used anymore
func (s *Session) IsExpired() bool {
	return s.Expiration <= time.Now().Unix()
}

// IsAdmin is if the user has the ADMIN privileges, no matter their state. Use
// HasPrivileges to check if they are allowed to do something.
func (u *DBUser) IsAdmin() bool {
	return u.Privileges != nil && *u.Privileges == genuser.Privileges_ADMIN
}

// HasPrivileges is if the user is active and has at least these privileges, for
// example a DOCTOR also has the privileges of STAFF.
func (u *DBUser) HasPrivileges(minimum genuser.Privileges) bool {
	// Relies on the privileges being in order in the proto file
	return u.State == genuser.State_ACTIVE && u.Privileges != nil && *u.Privileges >= minimum
}

// ToProto converts the user to what we send to clients. Leaves out the password
// hash, the sessions, and the API keys. Users without privileges get NONE.
func (u *DBUser) ToProto() *genuser.User {
	converted := &genuser.User{
		Uuid:       u.UUID.String(),
		Username:   u.Username,
		FirstName:  u.FirstName,
		LastName:   u.LastName,
		Alias:      u.Alias,
		Privileges: genuser.Privileges_NONE,
		State:      u.State,
	}
	if u.UserCode != nil {
		converted.UserCode = new(int32(*u.UserCode))
	}
	if u.Privileges != nil {
		converted.Privileges = *u.Privileges
	}
	return converted
}

// ToProto converts the session to what we send to clients. Leaves out the hash
// of the session token.
func (s *Session) ToProto() *genauth.Session {
	return &genauth.Session{
		Uuid:       s.UUID.String(),
		Expiration: s.Expiration,
		Device:     s.DeviceName,
	}
}

// ApplyIndexes creates the indexes on the users collection. Does nothing if
// they already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// Usernames are unique
		{
			Keys:    bson.D{{Key: "username", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// User codes are unique. Only covers users that have one, otherwise two
		// users without a code would count as duplicates.
		{
			Keys: bson.D{{Key: "user_code", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(
				bson.D{{Key: "user_code", Value: bson.D{{Key: "$type", Value: "number"}}}}),
		},
		// Index on user states
		{
			Keys:    bson.D{{Key: "state", Value: 1}},
			Options: options.Index(),
		},
		// Index on session tokens, every authenticated request looks one up
		{
			Keys: bson.D{{Key: "sessions.hashed_session_token", Value: 1}},
		},
		// Every request with an API key looks one up by its UUID, and they are unique. Only
		// covers users that have one, otherwise two users without one would count as
		// duplicates. With $type instead of $exists, Mongo wouldn't use it for looking one up.
		{
			Keys: bson.D{{Key: "api_keys.api_key_uuid", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(
				bson.D{{Key: "api_keys.api_key_uuid", Value: bson.D{{Key: "$exists", Value: true}}}}),
		},
		// Index on the hashes of API keys
		{
			Keys: bson.D{{Key: "api_keys.hashed_secret", Value: 1}},
		},
	})
	if err != nil {
		log.Error("Unable to apply indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}

// Gets any problems with the provided user. Pretty much only checks that the inputs are within their bounds.
// Gathers all problems at once and returns them to the caller. Nil if there are no problems.
// The password is the plain one, before hashing, because the user only has its hash.
func GetProblems(cfg *config.ServerConfig, user *DBUser, password string) *genutil.ProblemList {

	problems := genutil.ProblemList{}

	if prb := util.GetNormalFieldStrRangeProblem(genutil.Field_USERNAME, user.Username, cfg.UsernameMaxLen, cfg.UsernameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if prb := util.GetNormalFieldStrRangeProblem(genutil.Field_FIRST_NAME, user.FirstName, cfg.FirstNameMaxLen, cfg.FirstNameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if prb := util.GetNormalFieldStrRangeProblem(genutil.Field_LAST_NAME, user.LastName, cfg.LastNameMaxLen, cfg.LastNameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if user.Alias != nil {
		if prb := util.GetNormalFieldStrRangeProblem(genutil.Field_ALIAS, *user.Alias, cfg.AliasMaxLen, cfg.AliasMinLen, false); prb != nil {
			problems.Problems = append(problems.Problems, prb)
		}
	}
	if user.UserCode != nil {
		if prb := util.GetNormalFieldIntRangeProblem(genutil.Field_USER_CODE, *user.UserCode, cfg.UserCodeMax, cfg.UserCodeMin); prb != nil {
			problems.Problems = append(problems.Problems, prb)
		}
	}
	if prb := getPrivilegesProblem(user.Privileges); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if prb := util.GetPasswordProblem(cfg, password); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}

	if len(problems.Problems) == 0 {
		return nil
	}
	return &problems
}

// getPrivilegesProblem checks that the privileges are set, and in the enum. Clients
// can also send other numbers.
func getPrivilegesProblem(privileges *genuser.Privileges) *genutil.Problem {
	message := ""
	if privileges == nil {
		message = "Required"
	} else if _, known := genuser.Privileges_name[int32(*privileges)]; !known {
		message = "Must be valid privileges"
	} else {
		return nil
	}
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Message:     message,
		Field:       new(genutil.Field_PRIVILEGES),
	}
}

func BuildSession(cfg *config.ServerConfig, device, hashedToken string) *Session {
	now := time.Now().Unix()

	session := Session{}
	session.DeviceName = device
	session.HashedSessionToken = hashedToken
	session.UUID = uuid.New()
	session.Expiration = now + cfg.SessionLengthSeconds

	return &session
}
