package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// apiKeyUUIDField is where the UUIDs of API keys are. Has a unique index. That one only
// covers users who have an API key, so Mongo only uses it if the filter has this field by
// itself, and not inside of $elemMatch.
const apiKeyUUIDField = "api_keys.api_key_uuid"

// AddAPIKey adds an API key to an active user. A user can't have more than MaxAPIKeys,
// even if they make many at once. Paused and expired ones count too.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - userUUID: UUID of the owner. Check that they exist and are active first, otherwise the problem will say they have too many API keys.
//   - key: Not validated
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the API key was added.
func AddAPIKey(ctx context.Context, db *mongo.Database, userUUID uuid.UUID, key user.APIKey) *genutil.Problem {
	// Only matches if there is room for another one
	count := bson.M{"$size": bson.M{"$ifNull": bson.A{"$api_keys", bson.A{}}}}
	result, err := db.Collection(user.Collection).UpdateOne(ctx, bson.M{
		"_id":   userUUID,
		"state": genuser.State_ACTIVE,
		"$expr": bson.M{"$lt": bson.A{count, config.GetServerConfig().MaxAPIKeys}},
	}, bson.M{"$push": bson.M{"api_keys": key}})
	if err != nil {
		return makeServerProblem("Unable to make the API key", err)
	}
	if result.MatchedCount == 0 {
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "Too many API keys. Delete one first.",
		}
	}
	return nil
}

// FindUserByAPIKey finds the user that an API key belongs to. Doesn't check anything else,
// so the user can be disabled, and the API key paused or expired.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - apiKeyUUID:
//
// # Returns
//
//   - *user.DBUser: Nil if the API key doesn't exist
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindUserByAPIKey(ctx context.Context, db *mongo.Database, apiKeyUUID uuid.UUID) (*user.DBUser, *genutil.Problem) {
	return getOneUserFromFilter(ctx, db, bson.M{apiKeyUUIDField: apiKeyUUID})
}

// GetUsersWithAPIKeys gets everyone who has at least one API key, in any state.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []user.DBUser: Sorted by username. Only their UUID, Username, and APIKeys are set, and those don't have their hash. So don't save these users back to the database.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetUsersWithAPIKeys(ctx context.Context, db *mongo.Database) ([]user.DBUser, *genutil.Problem) {
	var users []user.DBUser
	cursor, err := db.Collection(user.Collection).Find(ctx, hasAPIKeys(nil), options.Find().
		SetSort(bson.D{{Key: "username", Value: 1}}).
		SetProjection(bson.M{
			"username": 1, apiKeyUUIDField: 1, "api_keys.name": 1, "api_keys.description": 1,
			"api_keys.state": 1, "api_keys.created": 1, "api_keys.expiration": 1,
		}))
	if err == nil {
		// All also closes the cursor
		err = cursor.All(ctx, &users)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the API keys", err)
	}
	return users, nil
}

// SetAPIKeyState pauses or resumes an API key. Doesn't touch the others of the user, also
// if those are changed at the same time.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - owner: UUID of the user it has to belong to. Nil if it can be anyone's.
//   - apiKeyUUID:
//   - state: The new state. Not a problem if it's already in it.
//
// # Returns
//
//   - *user.DBUser: The owner after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it's in this state now.
func SetAPIKeyState(ctx context.Context, db *mongo.Database, owner *uuid.UUID, apiKeyUUID uuid.UUID, state genapikey.ApiKeyState) (*user.DBUser, *genutil.Problem) {
	// $ is the one that matched the filter
	return decodeAPIKeyOwner("Unable to change the API key", db.Collection(user.Collection).FindOneAndUpdate(ctx,
		ownedBy(owner, bson.M{apiKeyUUIDField: apiKeyUUID}), bson.M{"$set": bson.M{"api_keys.$.state": state}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)))
}

// PauseAllAPIKeys pauses all the API keys of a user, or of everyone.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - owner: UUID of the user they have to belong to. Nil for everyone's.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if all of them are paused now, also if there were none.
func PauseAllAPIKeys(ctx context.Context, db *mongo.Database, owner *uuid.UUID) *genutil.Problem {
	if _, err := db.Collection(user.Collection).UpdateMany(ctx, hasAPIKeys(owner),
		bson.M{"$set": bson.M{"api_keys.$[].state": genapikey.ApiKeyState_PAUSED}}); err != nil {
		return makeServerProblem("Unable to pause all the API keys", err)
	}
	return nil
}

// DeleteAPIKey removes an API key from its user.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - owner: UUID of the user it has to belong to. Nil if it can be anyone's.
//   - apiKeyUUID:
//
// # Returns
//
//   - *user.DBUser: The owner after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was deleted.
func DeleteAPIKey(ctx context.Context, db *mongo.Database, owner *uuid.UUID, apiKeyUUID uuid.UUID) (*user.DBUser, *genutil.Problem) {
	return decodeAPIKeyOwner("Unable to delete the API key", db.Collection(user.Collection).FindOneAndUpdate(ctx,
		ownedBy(owner, bson.M{apiKeyUUIDField: apiKeyUUID}), bson.M{"$pull": bson.M{"api_keys": bson.M{"api_key_uuid": apiKeyUUID}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)))
}

// DeleteAllAPIKeys removes all the API keys of a user, or of everyone.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - owner: UUID of the user they have to belong to. Nil for everyone's.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there are none left, also if there were none.
func DeleteAllAPIKeys(ctx context.Context, db *mongo.Database, owner *uuid.UUID) *genutil.Problem {
	if _, err := db.Collection(user.Collection).UpdateMany(ctx, hasAPIKeys(owner), bson.M{"$set": bson.M{"api_keys": bson.A{}}}); err != nil {
		return makeServerProblem("Unable to delete all the API keys", err)
	}
	return nil
}

// ownedBy adds the user to a filter. Nil matches everyone.
func ownedBy(owner *uuid.UUID, filter bson.M) bson.M {
	if owner != nil {
		filter["_id"] = *owner
	}
	return filter
}

// hasAPIKeys is a filter for users who have at least one. Nil matches everyone.
func hasAPIKeys(owner *uuid.UUID) bson.M {
	return ownedBy(owner, bson.M{apiKeyUUIDField: bson.M{"$exists": true}})
}

// decodeAPIKeyOwner gets the owner of an API key from a result, or the problem if there
// isn't one
func decodeAPIKeyOwner(message string, result *mongo.SingleResult) (*user.DBUser, *genutil.Problem) {
	var owner user.DBUser
	err := result.Decode(&owner)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "API key not found",
			Field:       new(genutil.Field_API_KEY_UUID),
		}
	}
	if err != nil {
		return nil, makeServerProblem(message, err)
	}
	return &owner, nil
}
