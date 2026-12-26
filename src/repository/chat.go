package repository

import (
	"context"
	"errors"
	"iter"

	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// ChatFilter is which chats to get. Fields that are nil don't matter.
type ChatFilter struct {
	Owner         *uuid.UUID
	Transcription *uuid.UUID

	// Only the ones after this one
	After *ChatPosition
}

// ChatPosition is where a chat is in the list
type ChatPosition struct {
	Updated int64
	UUID    uuid.UUID
}

// AddChat inserts a new chat exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - added:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddChat(ctx context.Context, db *mongo.Database, added chat.DBChat) *genutil.Problem {
	if _, err := db.Collection(chat.Collection).InsertOne(ctx, added); err != nil {
		return makeServerProblem("Unable to start a chat", err)
	}
	return nil
}

// GetChats gets the chats that changed last, newest first and without their text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - filter:
//   - limit: Max number to get
//
// # Returns
//
//   - []chat.DBChat: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetChats(ctx context.Context, db *mongo.Database, filter ChatFilter, limit int64) ([]chat.DBChat, *genutil.Problem) {
	query := bson.M{}
	if filter.Owner != nil {
		query["user_uuid"] = *filter.Owner
	}
	if filter.Transcription != nil {
		query["transcription_uuid"] = *filter.Transcription
	}
	if filter.After != nil {
		query["$or"] = bson.A{
			bson.M{"updated": bson.M{"$lt": filter.After.Updated}},
			bson.M{"updated": filter.After.Updated, "_id": bson.M{"$lt": filter.After.UUID}},
		}
	}
	return findChats(ctx, db, query, options.Find().SetLimit(limit).
		SetSort(bson.D{{Key: "updated", Value: -1}, {Key: "_id", Value: -1}}))
}

// findChats gets chats without their text
func findChats(ctx context.Context, db *mongo.Database, filter bson.M, opts *options.FindOptionsBuilder) ([]chat.DBChat, *genutil.Problem) {
	found := []chat.DBChat{}
	cursor, err := db.Collection(chat.Collection).Find(ctx, filter, opts.SetProjection(withoutChunks))
	if err == nil {
		err = cursor.All(ctx, &found)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the chats", err)
	}
	return found, nil
}

// FindChat gets a chat, without its text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - chatUUID:
//
// # Returns
//
//   - *chat.DBChat: Nil if it doesn't exist, or if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindChat(ctx context.Context, db *mongo.Database, chatUUID uuid.UUID) (*chat.DBChat, *genutil.Problem) {
	return findChat(ctx, db, chatUUID, withoutChunks)
}

// GetChatChunks gets the text of a chat.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - chatUUID:
//   - skip: How many to leave out at the start. They are only added to, so that's how many you already have.
//
// # Returns
//
//   - []chat.Chunk: Empty if there are none, or if it doesn't exist
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetChatChunks(ctx context.Context, db *mongo.Database, chatUUID uuid.UUID, skip int) ([]chat.Chunk, *genutil.Problem) {
	found, problem := findChat(ctx, db, chatUUID, bson.M{"chunks": bson.M{"$slice": bson.A{skip, allChunks}}})
	if found == nil {
		return nil, problem
	}
	return found.Chunks, nil
}

func findChat(ctx context.Context, db *mongo.Database, chatUUID uuid.UUID, projection bson.M) (*chat.DBChat, *genutil.Problem) {
	var found chat.DBChat
	err := db.Collection(chat.Collection).FindOne(ctx, bson.M{"_id": chatUUID}, options.FindOne().SetProjection(projection)).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, makeServerProblem("Unable to look up the chat", err)
	}
	return &found, nil
}

// AskAgain makes the AI answer, after adding a message or after it gave up. Only if it
// isn't answering already.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - chatUUID:
//   - owner: It has to be their chat
//   - message: Added to the end. Nil to try again, which is only possible if there is a problem.
//
// # Returns
//
//   - *chat.DBChat: After the change, without its text. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func AskAgain(ctx context.Context, db *mongo.Database, chatUUID, owner uuid.UUID, message *chat.Chunk) (*chat.DBChat, *genutil.Problem) {
	filter := bson.M{"_id": chatUUID, "user_uuid": owner, "state": genchat.ChatState_READY}
	set := bson.M{"state": genchat.ChatState_ANSWERING, "problem": nil}
	update := bson.M{"$set": set, "$inc": bson.M{"turn": 1}}
	if message != nil {
		set["updated"] = message.Time
		update["$push"] = bson.M{"chunks": message}
	} else {
		filter["problem"] = bson.M{"$ne": nil}
	}

	var changed chat.DBChat
	err := db.Collection(chat.Collection).FindOneAndUpdate(ctx, filter, update,
		options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(withoutChunks)).Decode(&changed)
	if err == nil {
		return &changed, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeServerProblem("Unable to ask the AI", err)
	}

	current, problem := FindChat(ctx, db, chatUUID)
	if problem != nil {
		return nil, problem
	}
	if current == nil || current.UserUUID != owner {
		return nil, MakeChatNotFoundProblem()
	}
	text := "The AI is still answering. Wait until it's done."
	if message == nil && current.State == genchat.ChatState_READY {
		text = "The last message already has an answer"
	}
	return nil, &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: text, Field: new(genutil.Field_CHAT_UUID)}
}

// AddAnswer saves the answer to the last message. Does nothing if it already has one.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - chatUUID:
//   - turn: The one that it's an answer to
//   - answer:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddAnswer(ctx context.Context, db *mongo.Database, chatUUID uuid.UUID, turn int64, answer chat.Chunk) *genutil.Problem {
	_, err := db.Collection(chat.Collection).UpdateOne(ctx,
		bson.M{"_id": chatUUID, "turn": turn, "state": genchat.ChatState_ANSWERING},
		bson.M{
			"$push": bson.M{"chunks": answer},
			"$set":  bson.M{"state": genchat.ChatState_READY, "problem": nil, "updated": answer.Time},
		})
	if err != nil {
		return makeServerProblem("Unable to save an answer", err)
	}
	return nil
}

// SetAnswerProblem saves why there is no answer yet. Does nothing if there is one.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - chatUUID:
//   - turn: The one without an answer
//   - message: Safe to send to clients
//   - giveUp: If we stop trying, so the user can send something else
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func SetAnswerProblem(ctx context.Context, db *mongo.Database, chatUUID uuid.UUID, turn int64, message string, giveUp bool) *genutil.Problem {
	set := bson.M{"problem": message}
	if giveUp {
		set["state"] = genchat.ChatState_READY
	}
	_, err := db.Collection(chat.Collection).UpdateOne(ctx,
		bson.M{"_id": chatUUID, "turn": turn, "state": genchat.ChatState_ANSWERING}, bson.M{"$set": set})
	if err != nil {
		return makeServerProblem("Unable to save the problem of a chat", err)
	}
	return nil
}

// WatchUnansweredChats gets every chat that needs an answer, and then all of them again
// every time that a chat is started, or its state changes. Use it with range, the same as
// WatchUser.
//
// # Parameters
//
//   - ctx: Cancel it to stop watching
//   - db: DB Client
//
// # Returns
//
//   - iter.Seq2[[]jobs.ID, *genutil.Problem]: If there is a problem, then it's the last thing you get.
func WatchUnansweredChats(ctx context.Context, db *mongo.Database) iter.Seq2[[]jobs.ID, *genutil.Problem] {
	return watchStates(ctx, db, chat.Collection, "Unable to watch the chats", func() ([]jobs.ID, *genutil.Problem) {
		unanswered, problem := findChats(ctx, db, bson.M{"state": genchat.ChatState_ANSWERING}, options.Find())
		ids := []jobs.ID{}
		for _, current := range unanswered {
			ids = append(ids, jobs.ID{UUID: current.UUID, Turn: current.Turn})
		}
		return ids, problem
	})
}

// MakeChatNotFoundProblem makes the problem for a chat that doesn't exist, or that belongs
// to someone else
func MakeChatNotFoundProblem() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_NOT_FOUND,
		Message:     "Chat not found",
		Field:       new(genutil.Field_CHAT_UUID),
	}
}
