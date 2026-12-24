package repository

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// RegisterUser inserts a new user exactly as given. The caller sets every
// field, including the UUID and state, normalizes the username and hashes the
// password.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user to insert
//
// # Returns
//
//   - *genutil.ProblemList: Problems that are safe to send to the client. Nil if the user was saved.
func RegisterUser(ctx context.Context, db *mongo.Database, dbUser user.DBUser) *genutil.ProblemList {
	_, err := db.Collection(user.Collection).InsertOne(ctx, dbUser)
	if err == nil {
		return nil
	}

	if mongo.IsDuplicateKeyError(err) {
		problems := &genutil.ProblemList{}

		// keyPattern says which unique index was violated
		if writeException, ok := errors.AsType[mongo.WriteException](err); ok {
			for _, writeError := range writeException.WriteErrors {
				if _, lookupErr := writeError.Raw.LookupErr("keyPattern", "username"); lookupErr == nil {
					problems.Problems = append(problems.Problems, &genutil.Problem{
						ProblemType: genutil.ProblemType_UNAVAILABLE,
						Message:     "Username is already taken",
						Field:       new("username"),
					})
				}
				if _, lookupErr := writeError.Raw.LookupErr("keyPattern", "user_code"); lookupErr == nil {
					problems.Problems = append(problems.Problems, &genutil.Problem{
						ProblemType: genutil.ProblemType_UNAVAILABLE,
						Message:     "User code is already taken",
						Field:       new("user_code"),
					})
				}
			}
		}

		// If we didn't recognize the index, fall through to the server error
		if len(problems.Problems) > 0 {
			return problems
		}
	}

	// Only log the details, clients shouldn't see database errors
	log.Error("Unable to register user:")
	log.Error("%v", err)
	return &genutil.ProblemList{Problems: []*genutil.Problem{{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Unable to register user. Try again later.",
	}}}
}

// FindUserByUUID gets the user with this uuid, or a problem that is safe to
// send to the client: SERVER_ERROR if the
// database failed. The problem is nil if the user was found.
//
// # Parameters
//
//   - ctx: Context
//   - db: DB Client
//   - userUUID: UUID of the user we are retreiving
//
// # Returns
//
//   - *user.DBUser: Pointer to the user that we found. Nil if the user does not exist.
//   - *genutil.Problem: Pointer to a problem that came up while finding the user.
func FindUserByUUID(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) (*user.DBUser, *genutil.Problem) {
	var found user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, bson.D{{Key: "_id", Value: userUUID}}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to find user %s:", userUUID)
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to look up user. Try again later.",
		}
	}
	return &found, nil
}

// Finds a user by their unique username.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - username: Username of the user we are retriving
//
// # Returns
//
//   - *user.DBUser: Pointer to the user with the requested username. Nil if the user doesn't exist.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindByUsername(ctx context.Context, db *mongo.Database, username string) (*user.DBUser, *genutil.Problem) {
	filter := bson.D{{Key: "username", Value: username}}
	return getOneUserFromFilter(ctx, db, filter)
}

// Finds a user by their unique user code.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userCode: Unique integer code associated with the user
//
// # Returns
//
//   - *user.DBUser: Pointer to the user with the requested username. Nil if the user doesn't exist.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindByUserCode(ctx context.Context, db *mongo.Database, userCode int) (*user.DBUser, *genutil.Problem) {
	filter := bson.D{{Key: "user_code", Value: userCode}}
	return getOneUserFromFilter(ctx, db, filter)
}

// Get all users in the provided states.
//
// # Parameters
//
//   - ctx: Context for the request
//   - db: DB Client
//   - states: States we should search users for. For example, only get active users.
//
// # Returns
//
//   - []user.DBUser: List of users that match the query. Empty if no matches.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetAllUsersInState(ctx context.Context, db *mongo.Database, states []genuser.State) ([]user.DBUser, *genutil.Problem) {
	if len(states) == 0 {
		return nil, nil
	}

	filter := bson.D{
		{Key: "state", Value: bson.D{{Key: "$in", Value: states}}},
	}

	var users []user.DBUser
	cursor, err := db.Collection(user.Collection).Find(ctx, filter)
	if err == nil {
		// All also closes the cursor
		err = cursor.All(ctx, &users)
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to get users in states %v:", states)
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to get users. Try again later.",
		}
	}
	return users, nil
}

// SearchUsers finds the users whose searchable field contains every word of the
// search, in any order and ignoring case. Words can match in the middle of
// another word, so "than" finds jonathan.
//
// Sorted by state in the order given by states, then alphabetically by first
// name, then by UUID.
//
// # Parameters
//
//   - ctx: Context for the request
//   - db: DB Client
//   - search: What to search for. Blank matches every user in the states.
//   - limit: Max number of users that may be returned
//   - states: States we should search users for, in the order they should be sorted.
//
// # Returns
//
//   - []user.DBUser: List of users that match the search. Empty if no matches. HashedPassword is always blank, so don't save these users back to the database.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func SearchUsers(ctx context.Context, db *mongo.Database, search string, limit int64, states []genuser.State) ([]user.DBUser, *genutil.Problem) {
	if len(states) == 0 || limit <= 0 {
		return nil, nil
	}

	filter := bson.D{{Key: "state", Value: bson.D{{Key: "$in", Value: states}}}}
	words := bson.A{}
	for _, word := range strings.Fields(strings.ToLower(search)) {
		// Quoted so the search can't be used as a regex
		words = append(words, bson.D{{Key: "searchable", Value: bson.D{{Key: "$regex", Value: regexp.QuoteMeta(word)}}}})
	}
	if len(words) > 0 {
		filter = append(filter, bson.E{Key: "$and", Value: words})
	}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		// States are stored by name, so sorting by the field itself would put
		// DELETED before PENDING_APPROVAL
		{{Key: "$set", Value: bson.D{{Key: "state_order", Value: bson.D{{Key: "$indexOfArray", Value: bson.A{states, "$state"}}}}}}},
		{{Key: "$sort", Value: bson.D{{Key: "state_order", Value: 1}, {Key: "first_name", Value: 1}, {Key: "_id", Value: 1}}}},
		{{Key: "$limit", Value: limit}},
		{{Key: "$unset", Value: bson.A{"state_order", "hashed_password"}}},
	}

	var users []user.DBUser
	// Without a collation, every capital letter is sorted before the lowercase ones
	cursor, err := db.Collection(user.Collection).Aggregate(ctx, pipeline,
		options.Aggregate().SetCollation(&options.Collation{Locale: "en", Strength: 2}))
	if err == nil {
		// All also closes the cursor
		err = cursor.All(ctx, &users)
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to search users in states %v:", states)
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to search users. Try again later.",
		}
	}
	return users, nil
}

// AddSession adds a session to an active user. A user can't have more than
// MaxSessions sessions, even if they log in from many devices at once. Expired
// sessions count too, so call ClearExpiredSessions first.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who is logging in. Check that they exist and are active first, otherwise the problem will say they have too many sessions.
//   - session: The session to add
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the session was added.
func AddSession(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, session user.Session) *genutil.Problem {
	// Only matches if there is room for another session
	sessionCount := bson.M{"$size": bson.M{"$ifNull": bson.A{"$sessions", bson.A{}}}}
	filter := bson.M{
		"_id":   userUUID,
		"state": genuser.State_ACTIVE,
		"$expr": bson.M{"$lt": bson.A{sessionCount, config.GetServerConfig().MaxSessions}},
	}
	update := bson.M{"$push": bson.M{"sessions": session}}

	result, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to add session to user %s:", userUUID)
		log.Error("%v", err)
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to log in. Try again later.",
		}
	}
	if result.MatchedCount == 0 {
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "Too many active sessions. Log out on another device first.",
		}
	}
	return nil
}

// ClearExpiredSessions removes the expired sessions of a user. Does nothing if
// there are none, or if the user doesn't exist.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user whose sessions should be cleared
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func ClearExpiredSessionsByUuid(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) *genutil.Problem {
	expired := bson.M{"$lte": time.Now().Unix()}

	// Only matches if the user has an expired session
	filter := bson.M{
		"_id":                 userUUID,
		"sessions.expiration": expired,
	}
	update := bson.M{"$pull": bson.M{"sessions": bson.M{"expiration": expired}}}

	_, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to clear expired sessions of user %s:", userUUID)
		log.Error("%v", err)
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to clear expired sessions. Try again later.",
		}
	}
	return nil
}

func ClearExpiredSessionsByUsername(ctx context.Context, db *mongo.Database, username string) *genutil.Problem {
	expired := bson.M{"$lte": time.Now().Unix()}

	// Only matches if the user has an expired session
	filter := bson.M{
		"username":            username,
		"sessions.expiration": expired,
	}
	update := bson.M{"$pull": bson.M{"sessions": bson.M{"expiration": expired}}}

	_, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to clear expired sessions of user %s:", username)
		log.Error("%v", err)
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to clear expired sessions. Try again later.",
		}
	}
	return nil
}

// FindUserByHashedSessionToken finds the active user that a session belongs to.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - hashedSessionToken: Hash of the session token, see util.QuickInsecureHash
//
// # Returns
//
//   - *user.DBUser: Pointer to the user the session belongs to. Nil if the session doesn't exist, is expired, or the user isn't active.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindUserByHashedSessionToken(ctx context.Context, db *mongo.Database, hashedSessionToken string) (*user.DBUser, *genutil.Problem) {
	filter := bson.M{
		"state": genuser.State_ACTIVE,
		// $elemMatch so the token and expiration have to be from the same session
		"sessions": bson.M{"$elemMatch": bson.M{
			"hashed_session_token": hashedSessionToken,
			"expiration":           bson.M{"$gt": time.Now().Unix()},
		}},
	}

	return getOneUserFromFilter(ctx, db, filter)
}

func getOneUserFromFilter(ctx context.Context, db *mongo.Database, filter any) (*user.DBUser, *genutil.Problem) {
	var dbUser user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, filter).Decode(&dbUser)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to find user:")
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to find user, try again later.",
		}
	}
	return &dbUser, nil
}
