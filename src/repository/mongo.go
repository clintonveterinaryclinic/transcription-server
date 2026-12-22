package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// FindUserByUUID gets the user with this uuid, or a problem that is safe to
// send to the client: NOT_FOUND if there is no such user, SERVER_ERROR if the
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
//   - *user.DBUser: Pointer to the user that we found, only nil if there was a problem. If the requested user does not exist, a problem will be returned.
//   - *genutil.Problem: Pointer to a problem that came up while finding the user. Set if the user does not exist.
func FindUserByUUID(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) (*user.DBUser, *genutil.Problem) {
	var found user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, bson.D{{Key: "_id", Value: userUUID}}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
			Field:       new("uuid"),
		}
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

// FindByUsername
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - username: Username of the user we are retriving
//
// # Returns
//
//   - *user.DBUser: Pointer to the user with the requested username. Never nil if successful.
//   - *genutil.Problem: Pointer to a potential problem that came up. Set if the username cannot be found.
func FindByUsername(ctx context.Context, db *mongo.Database, username string) (*user.DBUser, *genutil.Problem) {

	filter := bson.D{{Key: "username", Value: username}}
	var dbUser user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, filter).Decode(dbUser)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
			Field:       new("username"),
		}
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to find user %s:", username)
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to find user, try again later.",
		}
	}
	return &dbUser, nil
}

// SearchUsers
//
// # Parameters
//
//   - ctx: Context for the request
//   - db: DB Client
//   - search: Search query as a string
//   - limit: Max number of users that may be returned
//   - states: States we should search users for, for example may be used to search only for active users.
//
// # Returns
//
//   - []user.DBUser: List of users that match the query. Empty if no matches.
//   - *genutil.Problem: Any potential problems that may come up, like a search query that is too long.
func SearchUsers(ctx context.Context, db *mongo.Database, search string, limit int64, states []genuser.State) ([]user.DBUser, *genutil.Problem) {
	return nil, nil
}
