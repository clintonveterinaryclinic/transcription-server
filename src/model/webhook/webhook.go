// Package webhook is what the database knows about webhooks
package webhook

import (
	"strings"

	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
	"github.com/google/uuid"
)

// Collection is where webhooks are stored
const Collection = "webhooks"

// Path is where the HTTP server has them, followed by the UUID
const Path = "/webhook/"

// Action is what a webhook does when it's called
type Action struct {
	// The room may be deleted by now
	RoomUUID uuid.UUID `bson:"room_uuid"`

	Verb genwebhook.WebhookVerb `bson:"verb"`
}

// Call is a time that a webhook was called
type Call struct {
	// Unix timestamp in seconds
	Time int64 `bson:"time"`

	// Copied from the webhook, because that can be changed later
	Action Action `bson:"action"`

	// Human readable, what the room was called then. Empty if it was already deleted.
	RoomName string `bson:"room_name"`

	// Why it didn't work. Safe to send to clients. Nil if it did.
	Problem *string `bson:"problem"`
}

// DBWebhook is how webhooks are represented in the database. All fields are mutable
// unless marked otherwise.
type DBWebhook struct {
	// Generated when it's added, and part of its URL. Everyone who knows it can call the
	// webhook, so never log it. Immutable
	UUID uuid.UUID `bson:"_id"`

	State genwebhook.WebhookState `bson:"state"`

	Action Action `bson:"action"`

	// Nil if it was never called. Calls while it's disabled don't count.
	LastCall *Call `bson:"last_call"`
}

// Update is a change to a webhook. Nil leaves a field as it is.
type Update struct {
	RoomUUID *uuid.UUID
	Verb     *genwebhook.WebhookVerb
	State    *genwebhook.WebhookState
}

// ToProto converts the action to what we send to clients.
func (a *Action) ToProto() *genwebhook.WebhookAction {
	return &genwebhook.WebhookAction{RoomUuid: a.RoomUUID.String(), Verb: a.Verb}
}

// ToProto converts the webhook to what we send to clients.
//
// # Parameters
//
//   - baseURL: Where other programs reach the HTTP server
//
// # Returns
//
//   - *genwebhook.Webhook:
func (w *DBWebhook) ToProto(baseURL string) *genwebhook.Webhook {
	converted := &genwebhook.Webhook{
		Uuid:   w.UUID.String(),
		Url:    strings.TrimRight(baseURL, "/") + Path + w.UUID.String(),
		State:  w.State,
		Action: w.Action.ToProto(),
	}
	if w.LastCall != nil {
		converted.LastCall = &genwebhook.WebhookCall{
			Time:     w.LastCall.Time,
			Action:   w.LastCall.Action.ToProto(),
			RoomName: w.LastCall.RoomName,
			Problem:  w.LastCall.Problem,
		}
	}
	return converted
}
