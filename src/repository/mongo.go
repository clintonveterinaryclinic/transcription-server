package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/protobuf/proto"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// FindUserByUUID gets the user with this uuid, or a problem that is safe to
// send to the client: MISSING if there is no such user, UNKNOWN if the
// database failed. The problem is nil if the user was found.
func FindUserByUUID(ctx context.Context, db *mongo.Database, userUUID uuid.UUID) (*user.DBUser, *genutil.Problem) {
	var found user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, bson.D{{Key: "_id", Value: userUUID}}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
			Field:       proto.String("uuid"),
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

func FindUserByUsername(ctx context.Context, db *mongo.Database, username string) (*user.DBUser, *genutil.Problem) {
	var dbUser user.DBUser
	err := db.Collection(user.Collection).FindOne(ctx, bson.D{{Key: "username", Value: username}}).Decode(&dbUser)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "User not found",
			Field:       proto.String("username"),
		}
	}
	if err != nil {
		// Only log the details, clients shouldn't see database errors
		log.Error("Unable to find user with username %s:", username)
		log.Error("%v", err)
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_SERVER_ERROR,
			Message:     "Unable to look up user. Try again later.",
		}
	}
	return &dbUser, nil
}

// Used for logging in
func FindByUsernameAndPassword()
