package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/webhook"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// GetWebhooks gets every webhook, always in the same order.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []webhook.DBWebhook: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetWebhooks(ctx context.Context, db *mongo.Database) ([]webhook.DBWebhook, *genutil.Problem) {
	webhooks := []webhook.DBWebhook{}
	cursor, err := db.Collection(webhook.Collection).Find(ctx, bson.M{}, options.Find().SetSort(bson.M{"_id": 1}))
	if err == nil {
		err = cursor.All(ctx, &webhooks)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the webhooks", err)
	}
	return webhooks, nil
}

// FindWebhook gets a webhook.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - webhookUUID:
//
// # Returns
//
//   - *webhook.DBWebhook: Nil if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up, also if it doesn't exist. Nil if there were no problems.
func FindWebhook(ctx context.Context, db *mongo.Database, webhookUUID uuid.UUID) (*webhook.DBWebhook, *genutil.Problem) {
	return decodeWebhook("Unable to look up the webhook", db.Collection(webhook.Collection).FindOne(ctx, bson.M{"_id": webhookUUID}))
}

// AddWebhook inserts a new webhook exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - added: Not validated
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddWebhook(ctx context.Context, db *mongo.Database, added webhook.DBWebhook) *genutil.Problem {
	if _, err := db.Collection(webhook.Collection).InsertOne(ctx, added); err != nil {
		return makeServerProblem("Unable to add the webhook", err)
	}
	return nil
}

// EditWebhook changes the fields of a webhook that are set in the update.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - webhookUUID:
//   - update: Not validated
//
// # Returns
//
//   - *webhook.DBWebhook: After the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was changed.
func EditWebhook(ctx context.Context, db *mongo.Database, webhookUUID uuid.UUID, update webhook.Update) (*webhook.DBWebhook, *genutil.Problem) {
	changes := bson.M{}
	if update.RoomUUID != nil {
		changes["action.room_uuid"] = *update.RoomUUID
	}
	if update.Verb != nil {
		changes["action.verb"] = *update.Verb
	}
	if update.State != nil {
		changes["state"] = *update.State
	}
	if len(changes) == 0 {
		// Mongo doesn't allow an empty $set
		return FindWebhook(ctx, db, webhookUUID)
	}
	return decodeWebhook("Unable to change the webhook", db.Collection(webhook.Collection).FindOneAndUpdate(ctx,
		bson.M{"_id": webhookUUID}, bson.M{"$set": changes}, options.FindOneAndUpdate().SetReturnDocument(options.After)))
}

// SaveWebhookCall saves the last time that a webhook was called. Does nothing if it was
// deleted in the meantime.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - webhookUUID:
//   - call:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func SaveWebhookCall(ctx context.Context, db *mongo.Database, webhookUUID uuid.UUID, call webhook.Call) *genutil.Problem {
	if _, err := db.Collection(webhook.Collection).UpdateByID(ctx, webhookUUID, bson.M{"$set": bson.M{"last_call": call}}); err != nil {
		return makeServerProblem("Unable to save when the webhook was called", err)
	}
	return nil
}

// DeleteWebhook removes a webhook from the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - webhookUUID:
//
// # Returns
//
//   - *webhook.DBWebhook: The one that was deleted. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was deleted.
func DeleteWebhook(ctx context.Context, db *mongo.Database, webhookUUID uuid.UUID) (*webhook.DBWebhook, *genutil.Problem) {
	return decodeWebhook("Unable to delete the webhook", db.Collection(webhook.Collection).FindOneAndDelete(ctx, bson.M{"_id": webhookUUID}))
}

// decodeWebhook gets the webhook from a result, or the problem if there isn't one
func decodeWebhook(message string, result *mongo.SingleResult) (*webhook.DBWebhook, *genutil.Problem) {
	var found webhook.DBWebhook
	err := result.Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Webhook not found",
			Field:       new(genutil.Field_WEBHOOK_UUID),
		}
	}
	if err != nil {
		return nil, makeServerProblem(message, err)
	}
	return &found, nil
}
