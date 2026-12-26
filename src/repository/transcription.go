package repository

import (
	"context"
	"errors"
	"iter"
	"slices"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// The text can be long, so leave it out if it isn't needed
var withoutChunks = bson.M{"chunks": 0}

// Mongo wants to know how many to get after skipping some, and this is more than what fits
const allChunks = 1 << 30

// GetActiveTranscriptions gets every transcription that isn't stopped, without its text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []transcription.DBTranscription: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetActiveTranscriptions(ctx context.Context, db *mongo.Database) ([]transcription.DBTranscription, *genutil.Problem) {
	return findTranscriptions(ctx, db, bson.M{"state": bson.M{"$in": transcription.ActiveStates}}, options.Find())
}

// GetLastTranscriptions gets the last transcription of every room, without its text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - map[uuid.UUID]transcription.DBTranscription: By the UUID of the room. If a room is being recorded, then it's that one.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetLastTranscriptions(ctx context.Context, db *mongo.Database) (map[uuid.UUID]transcription.DBTranscription, *genutil.Problem) {
	found := []transcription.DBTranscription{}
	cursor, err := db.Collection(transcription.Collection).Aggregate(ctx, mongo.Pipeline{
		{{Key: "$sort", Value: bson.D{{Key: "room_uuid", Value: 1}, {Key: "started", Value: -1}}}},
		{{Key: "$group", Value: bson.M{"_id": "$room_uuid", "last": bson.M{"$first": "$$ROOT"}}}},
		{{Key: "$replaceRoot", Value: bson.M{"newRoot": "$last"}}},
		{{Key: "$project", Value: withoutChunks}},
	})
	if err == nil {
		err = cursor.All(ctx, &found)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the last transcriptions", err)
	}
	// Two can start in the same second, but only one of them can still be active
	active, problem := GetActiveTranscriptions(ctx, db)
	if problem != nil {
		return nil, problem
	}
	last := map[uuid.UUID]transcription.DBTranscription{}
	for _, current := range append(found, active...) {
		last[current.RoomUUID] = current
	}
	return last, nil
}

// GetTranscriptions gets the transcriptions that were started last, newest first and
// without their text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - before: Only gets the ones that were started before this one. Nil for the newest.
//   - limit: Max number to get
//
// # Returns
//
//   - []transcription.DBTranscription: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetTranscriptions(ctx context.Context, db *mongo.Database, before *transcription.DBTranscription, limit int64) ([]transcription.DBTranscription, *genutil.Problem) {
	filter := bson.M{}
	if before != nil {
		filter["$or"] = bson.A{
			bson.M{"started": bson.M{"$lt": before.Started}},
			bson.M{"started": before.Started, "_id": bson.M{"$lt": before.UUID}},
		}
	}
	return findTranscriptions(ctx, db, filter, options.Find().SetLimit(limit).
		SetSort(bson.D{{Key: "started", Value: -1}, {Key: "_id", Value: -1}}))
}

// findTranscriptions gets transcriptions without their text
func findTranscriptions(ctx context.Context, db *mongo.Database, filter bson.M, opts *options.FindOptionsBuilder) ([]transcription.DBTranscription, *genutil.Problem) {
	found := []transcription.DBTranscription{}
	cursor, err := db.Collection(transcription.Collection).Find(ctx, filter, opts.SetProjection(withoutChunks))
	if err == nil {
		err = cursor.All(ctx, &found)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the transcriptions", err)
	}
	return found, nil
}

// FindTranscription gets a transcription, without its text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//
// # Returns
//
//   - *transcription.DBTranscription: Nil if it doesn't exist, or if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindTranscription(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID) (*transcription.DBTranscription, *genutil.Problem) {
	return findTranscription(ctx, db, transcriptionUUID, withoutChunks)
}

// GetChunks gets the text of a transcription.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//   - skip: How many to leave out at the start. They are only added to, so that's how many you already have.
//
// # Returns
//
//   - []transcription.Chunk: Empty if there are none, or if it doesn't exist
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetChunks(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID, skip int) ([]transcription.Chunk, *genutil.Problem) {
	found, problem := findTranscription(ctx, db, transcriptionUUID, bson.M{"chunks": bson.M{"$slice": bson.A{skip, allChunks}}})
	if found == nil {
		return nil, problem
	}
	return found.Chunks, nil
}

func findTranscription(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID, projection bson.M) (*transcription.DBTranscription, *genutil.Problem) {
	var found transcription.DBTranscription
	err := db.Collection(transcription.Collection).FindOne(ctx, bson.M{"_id": transcriptionUUID}, options.FindOne().SetProjection(projection)).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, makeServerProblem("Unable to look up the transcription", err)
	}
	return &found, nil
}

// AddTranscription inserts a new transcription exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - added: Its chunks can't be nil, that would be saved as null
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddTranscription(ctx context.Context, db *mongo.Database, added transcription.DBTranscription) *genutil.Problem {
	_, err := db.Collection(transcription.Collection).InsertOne(ctx, added)
	if isDuplicateOf(err, "room_uuid") {
		return &genutil.Problem{
			ProblemType: genutil.ProblemType_ALREADY_EXISTS,
			Message:     "This room is already being recorded",
			Field:       new(genutil.Field_ROOM_UUID),
		}
	}
	if err != nil {
		return makeServerProblem("Unable to start recording", err)
	}
	return nil
}

// ChangeRecordingState pauses, resumes, or stops a transcription. Does nothing if it's
// already like that.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//   - state: What to change it to
//   - now:
//
// # Returns
//
//   - *transcription.DBTranscription: After the change, without its text. Nil if there was a problem.
//   - bool: If it was changed
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func ChangeRecordingState(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID, state gentranscription.RecordingState, now time.Time) (*transcription.DBTranscription, bool, *genutil.Problem) {
	set := bson.M{"state": state, "problem": nil}
	if state == gentranscription.RecordingState_RECORDING {
		set["resumed_ms"] = now.UnixMilli()
	} else {
		// 0 if it was paused
		sinceResumed := bson.M{"$subtract": bson.A{now.UnixMilli(), bson.M{"$ifNull": bson.A{"$resumed_ms", now.UnixMilli()}}}}
		// Never negative, also if the clock of the computer was changed
		set["length_ms"] = bson.M{"$add": bson.A{"$length_ms", bson.M{"$max": bson.A{0, sinceResumed}}}}
		set["resumed_ms"] = nil
	}
	if state == gentranscription.RecordingState_STOPPED {
		set["stopped"] = now.Unix()
	}

	// From any other state that isn't stopped
	from := slices.DeleteFunc(slices.Clone(transcription.ActiveStates), func(s gentranscription.RecordingState) bool { return s == state })
	var changed transcription.DBTranscription
	err := db.Collection(transcription.Collection).FindOneAndUpdate(ctx,
		bson.M{"_id": transcriptionUUID, "state": bson.M{"$in": from}},
		// A pipeline, because it uses the fields that it has now
		mongo.Pipeline{{{Key: "$set", Value: set}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(withoutChunks)).Decode(&changed)
	if err == nil {
		return &changed, true, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, false, makeServerProblem("Unable to change the recording", err)
	}

	current, problem := FindTranscription(ctx, db, transcriptionUUID)
	switch {
	case problem != nil:
		return nil, false, problem
	case current == nil:
		return nil, false, MakeTranscriptionNotFoundProblem()
	case current.State != state:
		return nil, false, &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "The recording was already stopped",
			Field:       new(genutil.Field_TRANSCRIPTION_UUID),
		}
	}
	return current, false, nil
}

// AddChunks adds text to the end of a transcription. Also if it's paused or stopped,
// because the last text comes after that.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//   - chunks:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if they were saved.
func AddChunks(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID, chunks []transcription.Chunk) *genutil.Problem {
	_, err := db.Collection(transcription.Collection).UpdateByID(ctx, transcriptionUUID,
		bson.M{"$push": bson.M{"chunks": bson.M{"$each": chunks}}})
	if err != nil {
		return makeServerProblem("Unable to save the text of a transcription", err)
	}
	return nil
}

// SetRecordingProblem saves why nothing is transcribed right now. Does nothing if it
// isn't recording anymore. Problems with the database are only logged.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//   - message: Safe to send to clients. Nil if it works.
func SetRecordingProblem(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID, message *string) {
	_, err := db.Collection(transcription.Collection).UpdateOne(ctx,
		bson.M{"_id": transcriptionUUID, "state": gentranscription.RecordingState_RECORDING},
		bson.M{"$set": bson.M{"problem": message}})
	if err != nil && ctx.Err() == nil {
		makeServerProblem("Unable to save the problem of a recording", err)
	}
}

// WatchActiveTranscriptions gets every transcription that isn't stopped, and then all of
// them again every time one is started, paused, resumed, or stopped. Not when text is
// added. Use it with range, the same as WatchUser.
//
// # Parameters
//
//   - ctx: Cancel it to stop watching
//   - db: DB Client
//
// # Returns
//
//   - iter.Seq2[[]transcription.DBTranscription, *genutil.Problem]: Without their text. If there is a problem, then it's the last thing you get.
func WatchActiveTranscriptions(ctx context.Context, db *mongo.Database) iter.Seq2[[]transcription.DBTranscription, *genutil.Problem] {
	return watchStates(ctx, db, transcription.Collection, "Unable to watch the transcriptions", func() ([]transcription.DBTranscription, *genutil.Problem) {
		return GetActiveTranscriptions(ctx, db)
	})
}

// watchStates gets something, and then again every time that a document is added, deleted,
// or its state or turn changes.
//
// # Parameters
//
//   - ctx: Cancel it to stop watching
//   - db: DB Client
//   - collection: The one to watch
//   - message: For the problem if it doesn't work
//   - get:
//
// # Returns
//
//   - iter.Seq2[T, *genutil.Problem]: If there is a problem, then it's the last thing you get
func watchStates[T any](ctx context.Context, db *mongo.Database, collection, message string, get func() (T, *genutil.Problem)) iter.Seq2[T, *genutil.Problem] {
	return func(yield func(T, *genutil.Problem) bool) {
		var none T
		stream, err := db.Collection(collection).Watch(ctx, mongo.Pipeline{{{Key: "$match", Value: bson.M{"$or": bson.A{
			bson.M{"operationType": bson.M{"$ne": "update"}},
			bson.M{"updateDescription.updatedFields.state": bson.M{"$exists": true}},
			// Something that is running can start again without another state
			bson.M{"updateDescription.updatedFields.turn": bson.M{"$exists": true}},
		}}}}})
		if err != nil {
			if ctx.Err() == nil {
				yield(none, makeServerProblem(message, err))
			}
			return
		}
		// The context may be canceled by now, but the stream still has to be closed
		defer stream.Close(context.WithoutCancel(ctx))

		// Get them after the stream was opened, so we can't miss a change that
		// happens in between
		for {
			current, problem := get()
			if ctx.Err() != nil || !yield(current, problem) || problem != nil {
				return
			}
			if !stream.Next(ctx) {
				break
			}
		}
		if ctx.Err() == nil {
			yield(none, makeServerProblem(message, stream.Err()))
		}
	}
}

// MakeTranscriptionNotFoundProblem makes the problem for a transcription that doesn't exist
func MakeTranscriptionNotFoundProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_NOT_FOUND,
		Message:     "Transcription not found",
		Field:       new(genutil.Field_TRANSCRIPTION_UUID),
	}
}
