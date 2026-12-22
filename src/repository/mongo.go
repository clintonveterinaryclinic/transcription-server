package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// FindUserByUUID gets the user with this uuid, or a problem that is safe to
// send to the client: NOT_FOUND if there is no such user, SERVER_ERROR if the
// database failed. The problem is nil if the user was found.
//
// # Parameters
//
//   - ctx:
//   - db:
//   - userUUID:
//
// # Returns
//
//   - *user.DBUser:
//   - *genutil.Problem:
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

// FindByUsernameAndPassword
//
// # Parameters
//
//   - ctx:
//   - db:
//   - username:
//   - password:
//
// # Returns
//
//   - *user.DBUser:
//   - *genutil.Problem:
func FindByUsernameAndPassword(ctx context.Context, db *mongo.Database, username, password string) (*user.DBUser, *genutil.Problem) {
}

// SearchUsers
//
// # Parameters
//
//   - ctx:
//   - db:
//   - search:
//   - limit:
//   - states:
//
// # Returns
//
//   - []user.DBUser:
//   - *genutil.Problem:
func SearchUsers(ctx context.Context, db *mongo.Database, search string, limit int64, states genuser.) ([]user.DBUser, *genutil.Problem) {
}
