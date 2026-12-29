package repository

import (
	"bytes"
	"context"
	"errors"
	"iter"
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
						Field:       new(genutil.Field_USERNAME),
					})
				}
				if _, lookupErr := writeError.Raw.LookupErr("keyPattern", "user_code"); lookupErr == nil {
					problems.Problems = append(problems.Problems, &genutil.Problem{
						ProblemType: genutil.ProblemType_UNAVAILABLE,
						Message:     "User code is already taken",
						Field:       new(genutil.Field_USER_CODE),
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

// AdminExists checks if there is at least one admin, in any state.
//
// # Parameters
//
//   - ctx:
//   - db: DB Client
//
// # Returns
//
//   - bool: False if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func AdminExists(ctx context.Context, db *mongo.Database) (bool, *genutil.Problem) {
	count, err := db.Collection(user.Collection).CountDocuments(ctx,
		bson.M{"privileges": genuser.Privileges_ADMIN}, options.Count().SetLimit(1))
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to check if there are admins:")
		log.Error("%v", err)
		return false, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to look up admins. Try again later.",
		}
	}
	return count > 0, nil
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

// WatchUser gets a user, and then again every time anything about them changes, or
// anything in the other collections.
// Use it with range. It blocks until the next change, and stops when the context
// is canceled, when there is a problem, or when you break out of the loop.
//
// # Parameters
//
//   - ctx: Context of the request. Cancel it to stop watching.
//   - db: DB Client
//   - userUUID: UUID of the user to watch
//   - others: Collections to also watch. Can also be the users, to watch all of them. Uses one change stream for everything, because each one keeps a connection busy.
//
// # Returns
//
//   - iter.Seq2[*user.DBUser, *genutil.Problem]: The user as they are now. Nil if they don't exist (anymore). If there is a problem, then it's the last thing you get.
func WatchUser(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, others ...string) iter.Seq2[*user.DBUser, *genutil.Problem] {
	return func(yield func(*user.DBUser, *genutil.Problem) bool) {
		// Only changes to this user, not to the others. An update only has the
		// fields that changed, UpdateLookup adds the whole user.
		match := bson.A{bson.M{"ns.coll": user.Collection, "documentKey._id": userUUID}}
		for _, collection := range others {
			match = append(match, bson.M{"ns.coll": collection})
		}
		stream, err := db.Watch(ctx, mongo.Pipeline{{{Key: "$match", Value: bson.M{"$or": match}}}},
			options.ChangeStream().SetFullDocument(options.UpdateLookup))
		if err != nil {
			if ctx.Err() == nil {
				yield(nil, makeWatchProblem(userUUID, err))
			}
			return
		}
		// The context may be canceled by now, but the stream still has to be closed
		defer stream.Close(context.WithoutCancel(ctx))

		// Read the user after the stream was opened, so we can't miss a change
		// that happens in between
		current, problem := FindUserByUUID(ctx, db, userUUID)
		if ctx.Err() != nil || !yield(current, problem) || problem != nil {
			return
		}

		for stream.Next(ctx) {
			// Changes in the other collections don't change the user. If one of those is also
			// the users, then it can be about someone else. Not OK if it isn't about a document,
			// like when a collection is dropped.
			_, id, _ := stream.Current.Lookup("documentKey", "_id").BinaryOK()
			if stream.Current.Lookup("ns", "coll").StringValue() == user.Collection && bytes.Equal(id, userUUID[:]) {
				var event struct {
					FullDocument *user.DBUser `bson:"fullDocument"`
				}
				if err := stream.Decode(&event); err != nil {
					yield(nil, makeWatchProblem(userUUID, err))
					return
				}
				current = event.FullDocument
			}
			if !yield(current, nil) {
				return
			}
		}
		if ctx.Err() == nil {
			yield(nil, makeWatchProblem(userUUID, stream.Err()))
		}
	}
}

func makeWatchProblem(userUUID uuid.UUID, err error) *genutil.Problem {
	// Only log the details, clients shouldn't see database errors
	log.Error("Unable to watch user %s:", userUUID)
	log.Error("%v", err)
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Unable to watch for changes. Try again later.",
	}
}

// Times to try updating a user who is being changed by other requests
const updateDetailsTries = 5

// UpdateUserDetails changes the details of a user. Only writes the fields that
// are set in the update, and the searchable field that is made from them.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user to change
//   - update: The fields to change. Not validated, see DetailsUpdate.GetProblems.
//
// # Returns
//
//   - *user.DBUser: The user after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the user was changed.
func UpdateUserDetails(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, update user.DetailsUpdate) (*user.DBUser, *genutil.Problem) {
	for range updateDetailsTries {
		current, problem := FindUserByUUID(ctx, db, userUUID)
		if problem != nil {
			return nil, problem
		}
		if current == nil {
			return nil, makeUserNotFoundProblem()
		}

		// Searchable is made from all of these, so only update the user if none
		// of them changed since we read them. Otherwise it could be outdated.
		filter := bson.M{
			"_id":        userUUID,
			"username":   current.Username,
			"first_name": current.FirstName,
			"last_name":  current.LastName,
			"alias":      current.Alias,
			"user_code":  current.UserCode,
		}

		changes := bson.M{}
		if update.FirstName != nil {
			current.FirstName = *update.FirstName
			changes["first_name"] = current.FirstName
		}
		if update.LastName != nil {
			current.LastName = *update.LastName
			changes["last_name"] = current.LastName
		}
		if update.Alias != nil {
			current.Alias = update.Alias
			if *update.Alias == "" {
				current.Alias = nil
			}
			changes["alias"] = current.Alias
		}
		if update.LLMContext != nil {
			changes["llm_context"] = *update.LLMContext
		}
		if len(changes) == 0 {
			return current, nil
		}
		current.UpdateSearchable()
		changes["searchable"] = current.Searchable

		var updated user.DBUser
		err := db.Collection(user.Collection).FindOneAndUpdate(ctx, filter, bson.M{"$set": changes},
			options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&updated)
		if err == nil {
			return &updated, nil
		}
		if errors.Is(err, mongo.ErrNoDocuments) {
			// Another request changed the user, try again with the new details
			continue
		}
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to update user %s:", userUUID)
		log.Error("%v", err)
		return nil, makeUpdateUserProblem()
	}

	log.Error("Unable to update user %s, other requests kept changing them", userUUID)
	return nil, makeUpdateUserProblem()
}

func makeUpdateUserProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Unable to update user. Try again later.",
	}
}

// Doesn't have a field, because not every request that uses this has the UUID of
// the user in it. The service adds it for the ones that do.
func makeUserNotFoundProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_NOT_FOUND,
		Message:     "User not found",
	}
}

// UpdateUserState changes the state of a user, and removes all of their sessions. Also
// removes their API keys if they are deleted. In other states those stay, but only work
// while the user is ACTIVE.
// An admin can only be ACTIVE or DISABLED, anything else can only be done in the
// database itself.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user to change
//   - expected: The state the user should be in now. They aren't changed if they are in another one.
//   - state: The new state
//
// # Returns
//
//   - *user.DBUser: The user after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the user was changed.
func UpdateUserState(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, expected, state genuser.State) (*user.DBUser, *genutil.Problem) {
	allowedForAdmins := state == genuser.State_ACTIVE || state == genuser.State_DISABLED

	filter := bson.M{"_id": userUUID, "state": expected}
	if !allowedForAdmins {
		filter["privileges"] = bson.M{"$ne": genuser.Privileges_ADMIN}
	}
	fields := bson.M{"state": state, "sessions": bson.A{}}
	if state == genuser.State_DELETED {
		fields["api_keys"] = bson.A{}
	}
	updated, problem := setUserFields(ctx, db, filter, fields)
	if problem != nil || updated != nil {
		return updated, problem
	}

	// Find out why nothing matched
	current, problem := FindUserByUUID(ctx, db, userUUID)
	if problem != nil {
		return nil, problem
	}
	if current == nil {
		return nil, makeUserNotFoundProblem()
	}
	if !allowedForAdmins && current.IsAdmin() {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "An admin can only be active or disabled",
			Field:       new(genutil.Field_STATE),
		}
	}
	log.Warn("User %s is %s instead of %s, so their state wasn't changed", userUUID, current.State, expected)
	return nil, &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "The state of this user was just changed by someone else. Check it and try again.",
		Field:       new(genutil.Field_STATE),
	}
}

// UpdateUserPrivileges changes the privileges of a user. The privileges of an
// admin can't be lowered, that can only be done in the database itself.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user to change
//   - privileges: The new privileges
//
// # Returns
//
//   - *user.DBUser: The user after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the user was changed.
func UpdateUserPrivileges(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, privileges genuser.Privileges) (*user.DBUser, *genutil.Problem) {
	filter := bson.M{"_id": userUUID}
	if privileges != genuser.Privileges_ADMIN {
		filter["privileges"] = bson.M{"$ne": genuser.Privileges_ADMIN}
	}
	updated, problem := setUserFields(ctx, db, filter, bson.M{"privileges": privileges})
	if problem != nil || updated != nil {
		return updated, problem
	}

	// Find out why nothing matched
	current, problem := FindUserByUUID(ctx, db, userUUID)
	if problem != nil {
		return nil, problem
	}
	if current == nil {
		return nil, makeUserNotFoundProblem()
	}
	return nil, &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "The privileges of an admin can't be lowered here",
		Field:       new(genutil.Field_PRIVILEGES),
	}
}

// setUserFields sets fields of the user that matches the filter, and returns the
// user after the change. Both are nil if nobody matched. Doesn't update the
// searchable field, so don't set any that it is made from.
func setUserFields(ctx context.Context, db *mongo.Database, filter, fields bson.M) (*user.DBUser, *genutil.Problem) {
	var updated user.DBUser
	err := db.Collection(user.Collection).FindOneAndUpdate(ctx, filter, bson.M{"$set": fields},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to update user %v:", filter["_id"])
		log.Error("%v", err)
		return nil, makeUpdateUserProblem()
	}
	return &updated, nil
}

// AddPasswordAttempt counts an attempt to log in, unless the user has none left.
// Call it before checking the password. If it was after, then a lot of attempts
// at once could all be checked before the first one is counted.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user who someone is trying to log in as
//
// # Returns
//
//   - bool: If the password may be checked. False if the user is locked out, or if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func AddPasswordAttempt(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) (bool, *genutil.Problem) {
	filter := bson.M{
		"_id": userUUID,
		// $not also matches users that don't have the field yet
		"password_attempts": bson.M{"$not": bson.M{"$gte": config.GetServerConfig().MaxPasswordAttempts}},
	}
	update := bson.M{"$inc": bson.M{"password_attempts": 1}}

	result, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to count the password attempt of user %s:", userUUID)
		log.Error("%v", err)
		return false, makeUpdateUserProblem()
	}
	return result.MatchedCount > 0, nil
}

// ResetPasswordAttempts sets the password attempts of a user to 0, so they can log
// in again if they were locked out.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user to change
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the attempts were reset.
func ResetPasswordAttempts(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) *genutil.Problem {
	updated, problem := setUserFields(ctx, db, bson.M{"_id": userUUID}, bson.M{"password_attempts": 0})
	if problem == nil && updated == nil {
		return makeUserNotFoundProblem()
	}
	return problem
}

// ChangeUserPassword changes the password of a user, removes all of their
// sessions, and resets their password attempts. Refuses to change the password of an admin, that can only be done
// in the database itself.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user to change
//   - hashedPassword: Hash of the new password
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the password was changed.
func ChangeUserPassword(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, hashedPassword string) *genutil.Problem {
	// Checked in the filter so a user who becomes an admin right now is safe too
	filter := bson.M{"_id": userUUID, "privileges": bson.M{"$ne": genuser.Privileges_ADMIN}}
	update := bson.M{"$set": bson.M{"hashed_password": hashedPassword, "sessions": bson.A{}, "password_attempts": 0}}

	result, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to change the password of user %s:", userUUID)
		log.Error("%v", err)
		return makeUpdateUserProblem()
	}
	if result.MatchedCount > 0 {
		return nil
	}

	// Find out why nothing matched
	dbUser, problem := FindUserByUUID(ctx, db, userUUID)
	if problem != nil {
		return problem
	}
	if dbUser == nil {
		return makeUserNotFoundProblem()
	}
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "The password of an admin can't be changed here",
		Field:       new(genutil.Field_PASSWORD),
	}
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
//   - []user.DBUser: List of users that match the search. Empty if no matches. HashedPassword, Sessions, and APIKeys are always empty, so don't save these users back to the database.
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
		{{Key: "$unset", Value: bson.A{"state_order", "hashed_password", "sessions", "api_keys"}}},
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
//   - hashedPassword: The hash that the user's password was checked against. The session isn't added if the password has been changed since.
//   - session: The session to add
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the session was added.
func AddSession(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, hashedPassword string, session user.Session) *genutil.Problem {
	// Only matches if there is room for another session
	sessionCount := bson.M{"$size": bson.M{"$ifNull": bson.A{"$sessions", bson.A{}}}}
	filter := bson.M{
		"_id":             userUUID,
		"state":           genuser.State_ACTIVE,
		"hashed_password": hashedPassword,
		"$expr":           bson.M{"$lt": bson.A{sessionCount, config.GetServerConfig().MaxSessions}},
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

// ClearExpiredSessions removes the expired sessions of everyone. Only changes the users who
// have one.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func ClearExpiredSessions(ctx context.Context, db *mongo.Database) *genutil.Problem {
	expired := bson.M{"$lte": time.Now().Unix()}
	if _, err := db.Collection(user.Collection).UpdateMany(ctx, bson.M{"sessions.expiration": expired},
		bson.M{"$pull": bson.M{"sessions": bson.M{"expiration": expired}}}); err != nil {
		return makeServerProblem("Unable to clear expired sessions", err)
	}
	return nil
}

// GetUsersWithSessions gets everyone who has at least one session that isn't expired.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []user.DBUser: Sorted by username. Only their UUID, Username, FirstName, LastName, and Sessions are set, and those don't have their hash. Expired ones can be in it too. So don't save these users back to the database.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetUsersWithSessions(ctx context.Context, db *mongo.Database) ([]user.DBUser, *genutil.Problem) {
	var users []user.DBUser
	cursor, err := db.Collection(user.Collection).Find(ctx,
		bson.M{"sessions.expiration": bson.M{"$gt": time.Now().Unix()}}, options.Find().
			SetSort(bson.D{{Key: "username", Value: 1}}).
			SetProjection(bson.M{
				"username": 1, "first_name": 1, "last_name": 1,
				"sessions.session_uuid": 1, "sessions.expiration": 1, "sessions.device_name": 1,
			}))
	if err == nil {
		// All also closes the cursor
		err = cursor.All(ctx, &users)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the sessions", err)
	}
	return users, nil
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

// RemoveSessionByHashedToken removes the session with this token from a user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user the session belongs to
//   - hashedSessionToken: Hash of the session token, see util.QuickInsecureHash
//
// # Returns
//
//   - bool: If the session was removed. False if the user doesn't have it.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func RemoveSessionByHashedToken(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, hashedSessionToken string) (bool, *genutil.Problem) {
	return removeSession(ctx, db, userUUID, bson.M{"hashed_session_token": hashedSessionToken})
}

// RemoveSessionByUUID removes the session with this UUID from a user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user the session belongs to
//   - sessionUUID: UUID of the session
//
// # Returns
//
//   - bool: If the session was removed. False if the user doesn't have it, even if another user does.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func RemoveSessionByUUID(ctx context.Context, db *mongo.Database, userUUID, sessionUUID uuid.UUID) (bool, *genutil.Problem) {
	return removeSession(ctx, db, userUUID, bson.M{"session_uuid": sessionUUID})
}

// removeSession removes the sessions that match from a user. See
// RemoveSessionByHashedToken and RemoveSessionByUUID.
func removeSession(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, match bson.M) (bool, *genutil.Problem) {
	filter := bson.M{
		"_id":      userUUID,
		"sessions": bson.M{"$elemMatch": match},
	}
	update := bson.M{"$pull": bson.M{"sessions": match}}

	result, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		return false, makeLogoutProblem(userUUID, err)
	}
	return result.MatchedCount > 0, nil
}

// RemoveAllSessions removes every session of a user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the user
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func RemoveAllSessions(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) *genutil.Problem {
	filter := bson.M{"_id": userUUID}
	update := bson.M{"$set": bson.M{"sessions": bson.A{}}}

	_, err := db.Collection(user.Collection).UpdateOne(ctx, filter, update)
	if err != nil {
		return makeLogoutProblem(userUUID, err)
	}
	return nil
}

// makeLogoutProblem logs why we couldn't remove a session, and makes a problem
// that is safe to send to the client
func makeLogoutProblem(userUUID uuid.UUID, err error) *genutil.Problem {
	log.Error("Unable to remove sessions of user %s:", userUUID)
	log.Error("%v", err)
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Unable to log out. Try again later.",
	}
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
