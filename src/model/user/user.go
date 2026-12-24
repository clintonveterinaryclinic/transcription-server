package user

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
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

	// The privilege level of the user.
	// Stored as its name: GUEST, STAFF, DOCTOR, ADMIN, or nil if the user hasn't been approved yet.
	Privileges *genuser.Privileges `bson:"privileges"`

	// Optional numerical code for the user, for example a doctor code.
	UserCode *int `bson:"user_code"`

	// Internal string that is used when searching for users.
	// All the searchable fields concatenated together.
	// Not directly editable by users, but is automatically updated when any of the searchable items above are changed.
	Searchable string `bson:"searchable"`

	// State the user is in. Stored as its name: PENDING_APPROVAL, ACTIVE, or DELETED.
	State genuser.State `bson:"state"`

	// Sessions associated with the user
	Sessions []Session `bson:"sessions"`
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

	if prb := util.GetNormalFieldStrRangeProblem("username", user.Username, cfg.UsernameMaxLen, cfg.UsernameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if prb := util.GetNormalFieldStrRangeProblem("first_name", user.FirstName, cfg.FirstNameMaxLen, cfg.FirstNameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if prb := util.GetNormalFieldStrRangeProblem("last_name", user.LastName, cfg.LastNameMaxLen, cfg.LastNameMinLen, true); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}
	if user.Alias != nil {
		if prb := util.GetNormalFieldStrRangeProblem("alias", *user.Alias, cfg.AliasMaxLen, cfg.AliasMinLen, false); prb != nil {
			problems.Problems = append(problems.Problems, prb)
		}
	}
	if user.UserCode != nil {
		if prb := util.GetNormalFieldIntRangeProblem("user_code", *user.UserCode, cfg.UserCodeMax, cfg.UserCodeMin); prb != nil {
			problems.Problems = append(problems.Problems, prb)
		}
	}
	if prb := util.GetPasswordProblem(cfg, password); prb != nil {
		problems.Problems = append(problems.Problems, prb)
	}

	if len(problems.Problems) == 0 {
		return nil
	}
	return &problems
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
