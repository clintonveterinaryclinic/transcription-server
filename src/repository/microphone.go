package repository

import (
	"context"
	"errors"
	"iter"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// GetMicrophoneServers gets every microphone server, sorted by name.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []microphone.DBMicrophoneServer: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetMicrophoneServers(ctx context.Context, db *mongo.Database) ([]microphone.DBMicrophoneServer, *genutil.Problem) {
	servers := []microphone.DBMicrophoneServer{}
	cursor, err := db.Collection(microphone.Collection).Find(ctx, bson.M{}, options.Find().
		SetSort(bson.D{{Key: "name", Value: 1}}).
		// The same order as rooms
		SetCollation(&options.Collation{Locale: "en", NumericOrdering: true}))
	if err == nil {
		err = cursor.All(ctx, &servers)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the microphone servers", err)
	}
	return servers, nil
}

// WatchMicrophoneServers gets every microphone server, and then all of them again
// every time one changes. Use it with range, the same as WatchUser.
//
// # Parameters
//
//   - ctx: Cancel it to stop watching
//   - db: DB Client
//
// # Returns
//
//   - iter.Seq2[[]microphone.DBMicrophoneServer, *genutil.Problem]: If there is a problem, then it's the last thing you get.
func WatchMicrophoneServers(ctx context.Context, db *mongo.Database) iter.Seq2[[]microphone.DBMicrophoneServer, *genutil.Problem] {
	return func(yield func([]microphone.DBMicrophoneServer, *genutil.Problem) bool) {
		stream, err := db.Collection(microphone.Collection).Watch(ctx, mongo.Pipeline{})
		if err != nil {
			if ctx.Err() == nil {
				yield(nil, makeServerProblem("Unable to watch the microphone servers", err))
			}
			return
		}
		// The context may be canceled by now, but the stream still has to be closed
		defer stream.Close(context.WithoutCancel(ctx))

		// Get them after the stream was opened, so we can't miss a change that
		// happens in between
		for {
			servers, problem := GetMicrophoneServers(ctx, db)
			if ctx.Err() != nil || !yield(servers, problem) || problem != nil {
				return
			}
			if !stream.Next(ctx) {
				break
			}
		}
		if ctx.Err() == nil {
			yield(nil, makeServerProblem("Unable to watch the microphone servers", stream.Err()))
		}
	}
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
		return nil, makeServerProblem("Unable to look up the microphone server", err)
	}
	return &found, nil
}

// AddMicrophoneServer inserts a new microphone server exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - server: The one to insert. Not validated, see microphone.Update.GetProblems and microphone.NormalizeURL.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddMicrophoneServer(ctx context.Context, db *mongo.Database, server microphone.DBMicrophoneServer) *genutil.Problem {
	if _, err := db.Collection(microphone.Collection).InsertOne(ctx, server); err != nil {
		return makeSaveMicrophoneServerProblem("Unable to add the microphone server", err)
	}
	return nil
}

// EditMicrophoneServer changes the fields of a microphone server that are set in the
// update. It's offline after its URL changed, until we connect to the new one.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - serverUUID: UUID of the microphone server to change
//   - update: The fields to change. Not validated, see AddMicrophoneServer.
//
// # Returns
//
//   - *microphone.DBMicrophoneServer: The microphone server after the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was changed.
func EditMicrophoneServer(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID, update microphone.Update) (*microphone.DBMicrophoneServer, *genutil.Problem) {
	// A pipeline, so it can compare the URL with the current one. Literals, because
	// a name that starts with $ would be read as a field.
	changes := bson.M{"_id": "$_id"}
	if update.Name != nil {
		changes["name"] = bson.M{"$literal": *update.Name}
	}
	if update.URL != nil {
		literal := bson.M{"$literal": *update.URL}
		changes["url"] = literal
		changes["online"] = bson.M{"$and": bson.A{"$online", bson.M{"$eq": bson.A{"$url", literal}}}}
	}

	var updated microphone.DBMicrophoneServer
	err := db.Collection(microphone.Collection).FindOneAndUpdate(ctx, bson.M{"_id": serverUUID},
		mongo.Pipeline{{{Key: "$set", Value: changes}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeMicrophoneServerNotFoundProblem()
	}
	if err != nil {
		return nil, makeSaveMicrophoneServerProblem("Unable to change the microphone server", err)
	}
	return &updated, nil
}

// SaveMicrophones replaces the microphones of a microphone server with the ones it
// just sent, and marks it as online.
//
// # Parameters
//
//   - ctx:
//   - db: DB Client
//   - serverUUID: UUID of the microphone server
//   - url: Where they came from. Does nothing if the URL was changed since, or if the server was deleted.
//   - microphones: Every microphone that is available
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func SaveMicrophones(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID, url string, microphones []microphone.Microphone) *genutil.Problem {
	_, err := db.Collection(microphone.Collection).UpdateOne(ctx, bson.M{"_id": serverUUID, "url": url},
		bson.M{"$set": bson.M{"microphones": microphones, "online": true}})
	if err != nil {
		return makeServerProblem("Unable to save the microphones of a microphone server", err)
	}
	return nil
}

// SetMicrophoneServerOffline is for when we aren't connected to a microphone server
// anymore. Keeps its microphones.
//
// # Parameters
//
//   - ctx:
//   - db: DB Client
//   - serverUUID: UUID of the microphone server
//   - url: The one we were connected to, see SaveMicrophones
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func SetMicrophoneServerOffline(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID, url string) *genutil.Problem {
	_, err := db.Collection(microphone.Collection).UpdateOne(ctx, bson.M{"_id": serverUUID, "url": url, "online": true},
		bson.M{"$set": bson.M{"online": false}})
	if err != nil {
		return makeServerProblem("Unable to mark a microphone server as offline", err)
	}
	return nil
}

// DeleteMicrophoneServer removes a microphone server from the database. Doesn't
// change the rooms, see RemoveMicrophonesFromRooms.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - serverUUID: UUID of the microphone server to delete
//
// # Returns
//
//   - *microphone.DBMicrophoneServer: The one that was deleted. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was deleted.
func DeleteMicrophoneServer(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID) (*microphone.DBMicrophoneServer, *genutil.Problem) {
	var deleted microphone.DBMicrophoneServer
	err := db.Collection(microphone.Collection).FindOneAndDelete(ctx, bson.M{"_id": serverUUID}).Decode(&deleted)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeMicrophoneServerNotFoundProblem()
	}
	if err != nil {
		return nil, makeServerProblem("Unable to delete the microphone server", err)
	}
	return &deleted, nil
}

// RemoveMicrophonesFromRooms removes the microphone from every room that uses one of
// this microphone server.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - serverUUID: UUID of the microphone server. It doesn't have to exist.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func RemoveMicrophonesFromRooms(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID) *genutil.Problem {
	_, err := db.Collection(room.Collection).UpdateMany(ctx, bson.M{"microphone.microphone_server_uuid": serverUUID},
		bson.M{"$set": bson.M{"microphone": nil}})
	if err != nil {
		return makeServerProblem("Unable to remove the microphones from their rooms", err)
	}
	return nil
}

func makeMicrophoneServerNotFoundProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_NOT_FOUND,
		Message:     "Microphone server not found",
		Field:       new(genutil.Field_MICROPHONE_SERVER_UUID),
	}
}

// makeSaveMicrophoneServerProblem makes the problem for when a microphone server
// can't be saved, for example because its name is taken.
func makeSaveMicrophoneServerProblem(message string, err error) *genutil.Problem {
	var field genutil.Field
	var taken string
	switch {
	case isDuplicateOf(err, "name"):
		field, taken = genutil.Field_NAME, "Name is already taken"
	case isDuplicateOf(err, "url"):
		field, taken = genutil.Field_URL, "There already is a microphone server with this URL"
	default:
		return makeServerProblem(message, err)
	}
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     taken,
		Field:       new(field),
	}
}
