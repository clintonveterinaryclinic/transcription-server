package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// GetRooms gets every room, sorted by name.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []room.DBRoom: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetRooms(ctx context.Context, db *mongo.Database) ([]room.DBRoom, *genutil.Problem) {
	rooms := []room.DBRoom{}
	cursor, err := db.Collection(room.Collection).Find(ctx, bson.M{}, options.Find().
		SetSort(bson.D{{Key: "name", Value: 1}}).
		// So Exam 2 comes before Exam 10
		SetCollation(&options.Collation{Locale: "en", NumericOrdering: true}))
	if err == nil {
		err = cursor.All(ctx, &rooms)
	}
	if err != nil {
		return nil, makeRoomServerProblem("Unable to get the rooms", err)
	}
	return rooms, nil
}

// AddRoom inserts a new room exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbRoom: The room to insert. Not validated, see room.Update.GetProblems.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the room was saved.
func AddRoom(ctx context.Context, db *mongo.Database, dbRoom room.DBRoom) *genutil.Problem {
	if _, err := db.Collection(room.Collection).InsertOne(ctx, dbRoom); err != nil {
		return makeSaveRoomProblem("Unable to add the room", err)
	}
	return nil
}

// EditRoom changes the fields of a room that are set in the update.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - roomUUID: UUID of the room to change
//   - update: The fields to change. Not validated, see room.Update.GetProblems.
//
// # Returns
//
//   - *room.DBRoom: The room after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the room was changed.
func EditRoom(ctx context.Context, db *mongo.Database, roomUUID uuid.UUID, update room.Update) (*room.DBRoom, *genutil.Problem) {
	filter, changes := bson.M{"_id": roomUUID}, bson.M{}
	if update.Name != nil {
		changes["name"] = *update.Name
	}
	if update.ChangeMicrophone {
		changes["microphone"] = update.Microphone
	}

	var result *mongo.SingleResult
	if len(changes) == 0 {
		// Mongo doesn't allow an empty $set
		result = db.Collection(room.Collection).FindOne(ctx, filter)
	} else {
		result = db.Collection(room.Collection).FindOneAndUpdate(ctx, filter, bson.M{"$set": changes},
			options.FindOneAndUpdate().SetReturnDocument(options.After))
	}

	var updated room.DBRoom
	if err := result.Decode(&updated); errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeRoomNotFoundProblem()
	} else if err != nil {
		return nil, makeSaveRoomProblem("Unable to change the room", err)
	}
	return &updated, nil
}

// DeleteRoom removes a room from the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - roomUUID: UUID of the room to delete
//
// # Returns
//
//   - *room.DBRoom: The room that was deleted. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if the room was deleted.
func DeleteRoom(ctx context.Context, db *mongo.Database, roomUUID uuid.UUID) (*room.DBRoom, *genutil.Problem) {
	var deleted room.DBRoom
	err := db.Collection(room.Collection).FindOneAndDelete(ctx, bson.M{"_id": roomUUID}).Decode(&deleted)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeRoomNotFoundProblem()
	}
	if err != nil {
		return nil, makeRoomServerProblem("Unable to delete the room", err)
	}
	return &deleted, nil
}

// FindMicrophoneServerByUUID gets a microphone server, with its microphones.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - serverUUID:
//
// # Returns
//
//   - *microphone.DBMicrophoneServer: Nil if it doesn't exist, or if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindMicrophoneServerByUUID(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID) (*microphone.DBMicrophoneServer, *genutil.Problem) {
	var found microphone.DBMicrophoneServer
	err := db.Collection(microphone.Collection).FindOne(ctx, bson.M{"_id": serverUUID}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, makeRoomServerProblem("Unable to look up the microphone", err)
	}
	return &found, nil
}

func makeRoomNotFoundProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_NOT_FOUND,
		Message:     "Room not found",
		Field:       new(genutil.Field_ROOM_UUID),
	}
}

// makeSaveRoomProblem makes the problem for when a room can't be saved, for
// example because its name is taken.
func makeSaveRoomProblem(message string, err error) *genutil.Problem {
	var field genutil.Field
	var taken string
	switch {
	case isDuplicateOf(err, "name"):
		field, taken = genutil.Field_NAME, "Name is already taken"
	case isDuplicateOf(err, "microphone.microphone_uuid"):
		field, taken = genutil.Field_MICROPHONE_UUID, "Microphone is already used in another room"
	default:
		return makeRoomServerProblem(message, err)
	}
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     taken,
		Field:       new(field),
	}
}

// isDuplicateOf is if something wasn't saved because of the unique index on this key
func isDuplicateOf(err error, key string) bool {
	// keyPattern says which unique index was violated. Inserts and
	// FindOneAndUpdate return it in different errors.
	var raws []bson.Raw
	if writeException, ok := errors.AsType[mongo.WriteException](err); ok {
		for _, writeError := range writeException.WriteErrors {
			raws = append(raws, writeError.Raw)
		}
	}
	if commandError, ok := errors.AsType[mongo.CommandError](err); ok {
		raws = append(raws, commandError.Raw)
	}
	for _, raw := range raws {
		if _, lookupErr := raw.LookupErr("keyPattern", key); lookupErr == nil {
			return mongo.IsDuplicateKeyError(err)
		}
	}
	return false
}

// makeRoomServerProblem logs a database error, and makes the problem for the client
func makeRoomServerProblem(message string, err error) *genutil.Problem {
	// Only log the details, clients shouldn't see database errors
	log.Error("%s:", message)
	log.Error("%v", err)
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     message + ". Try again later.",
	}
}
