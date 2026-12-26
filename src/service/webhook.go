package service

import (
	"context"
	"slices"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/webhook"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
)

// SvcWatchWebhooks sends every webhook, and sends them again every time one changes or is
// called. Ends the stream if the user is no longer an ADMIN, because the interceptor only
// checks that when it starts. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchWebhooks(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*genwebhook.WatchWebhooksResponse) error) error {
	return watchWhileLoggedIn(ctx, db, dbUser, hashedSessionToken, send, func(ctx context.Context, current *user.DBUser) (*genwebhook.WatchWebhooksResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.PermissionDenied, "Only admins can do this")
		}
		webhooks, problem := repository.GetWebhooks(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		response := &genwebhook.WatchWebhooksResponse{}
		for _, current := range webhooks {
			response.Webhooks = append(response.Webhooks, webhookToProto(&current))
		}
		return response, nil
	}, webhook.Collection)
}

// SvcAddWebhook adds a new webhook, that works right away.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genwebhook.AddWebhookResponse: Never nil. Problems are safe to send to the client.
func SvcAddWebhook(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genwebhook.AddWebhookRequest) *genwebhook.AddWebhookResponse {
	failed := func(problems *genutil.ProblemList) *genwebhook.AddWebhookResponse {
		return &genwebhook.AddWebhookResponse{Result: &genwebhook.AddWebhookResponse_Problems{Problems: problems}}
	}
	update, problems := makeWebhookUpdate(ctx, db, &req.RoomUuid, &req.Verb, nil)
	if problems != nil {
		return failed(problems)
	}

	added := webhook.DBWebhook{
		UUID:   uuid.New(),
		State:  genwebhook.WebhookState_ACTIVE,
		Action: webhook.Action{RoomUUID: *update.RoomUUID, Verb: *update.Verb},
	}
	if problem := repository.AddWebhook(ctx, db, added); problem != nil {
		return failed(util.ProblemToProblemList(problem))
	}
	log.Info("Admin %s added a webhook to %s room %s", admin.Username, added.Action.Verb, added.Action.RoomUUID)
	return &genwebhook.AddWebhookResponse{Result: &genwebhook.AddWebhookResponse_Webhook{Webhook: webhookToProto(&added)}}
}

// SvcEditWebhook changes a webhook. Only changes the fields that are in the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genwebhook.EditWebhookResponse: Never nil. Problems are safe to send to the client.
func SvcEditWebhook(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genwebhook.EditWebhookRequest) *genwebhook.EditWebhookResponse {
	failed := func(problems *genutil.ProblemList) *genwebhook.EditWebhookResponse {
		return &genwebhook.EditWebhookResponse{Result: &genwebhook.EditWebhookResponse_Problems{Problems: problems}}
	}
	webhookUUID, problem := parseUUID(genutil.Field_WEBHOOK_UUID, req.GetWebhookUuid())
	if problem != nil {
		return failed(util.ProblemToProblemList(problem))
	}
	update, problems := makeWebhookUpdate(ctx, db, req.RoomUuid, req.Verb, req.State)
	if problems != nil {
		return failed(problems)
	}

	updated, problem := repository.EditWebhook(ctx, db, webhookUUID, update)
	if problem != nil {
		return failed(util.ProblemToProblemList(problem))
	}
	log.Info("Admin %s changed a webhook, it's %s and will %s room %s", admin.Username, updated.State, updated.Action.Verb, updated.Action.RoomUUID)
	return &genwebhook.EditWebhookResponse{Result: &genwebhook.EditWebhookResponse_Webhook{Webhook: webhookToProto(updated)}}
}

// SvcDeleteWebhook deletes a webhook.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genwebhook.DeleteWebhookResponse: Never nil. The problem is safe to send to the client.
func SvcDeleteWebhook(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genwebhook.DeleteWebhookRequest) *genwebhook.DeleteWebhookResponse {
	webhookUUID, problem := parseUUID(genutil.Field_WEBHOOK_UUID, req.GetWebhookUuid())
	if problem != nil {
		return &genwebhook.DeleteWebhookResponse{Problem: problem}
	}
	deleted, problem := repository.DeleteWebhook(ctx, db, webhookUUID)
	if problem != nil {
		return &genwebhook.DeleteWebhookResponse{Problem: problem}
	}
	log.Info("Admin %s deleted a webhook to %s room %s", admin.Username, deleted.Action.Verb, deleted.Action.RoomUUID)
	return &genwebhook.DeleteWebhookResponse{}
}

// SvcCallWebhook does the action of a webhook, and saves that it was called. There is no
// user, everyone who knows the UUID can do this.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - webhookUUID: From the URL
//
// # Returns
//
//   - *genutil.Problem: Safe to send to the client. Nil if the room is now how the webhook wants it, also if it already was.
func SvcCallWebhook(ctx context.Context, db *mongo.Database, webhookUUID string) *genutil.Problem {
	parsed, problem := parseUUID(genutil.Field_WEBHOOK_UUID, webhookUUID)
	if problem != nil {
		problem.ProblemType = genutil.ProblemType_NOT_FOUND
		problem.Message = "Webhook not found"
		return problem
	}
	called, problem := repository.FindWebhook(ctx, db, parsed)
	if problem != nil {
		return problem
	}
	if called.State != genwebhook.WebhookState_ACTIVE {
		return &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This webhook is disabled", Field: new(genutil.Field_WEBHOOK_UUID)}
	}

	call := webhook.Call{Time: time.Now().Unix(), Action: called.Action}
	dbRoom, problem := repository.FindRoomByUUID(ctx, db, called.Action.RoomUUID)
	if problem == nil {
		call.RoomName = dbRoom.Name
		problem = doWebhookAction(ctx, db, called.Action, dbRoom.Name)
	}
	if problem != nil {
		call.Problem = new(problem.GetMessage())
		log.Warn("A webhook to %s room %s didn't work: %s", called.Action.Verb, called.Action.RoomUUID, problem.GetMessage())
	}
	// Already logged if it doesn't work, and the action itself was done
	repository.SaveWebhookCall(ctx, db, parsed, call)
	return problem
}

// doWebhookAction starts, pauses, or stops recording in a room, the same way as when a user
// does it. So after stopping, the recorder still waits for the last text.
func doWebhookAction(ctx context.Context, db *mongo.Database, action webhook.Action, roomName string) *genutil.Problem {
	active, problem := repository.GetActiveTranscriptions(ctx, db)
	if problem != nil {
		return problem
	}
	index := slices.IndexFunc(active, func(t transcription.DBTranscription) bool { return t.RoomUUID == action.RoomUUID })

	if index < 0 {
		switch action.Verb {
		case genwebhook.WebhookVerb_START:
			started, problem := startRecording(ctx, db, action.RoomUUID, transcription.User{Name: "a webhook"})
			if problem.GetProblemType() == genutil.ProblemType_ALREADY_EXISTS {
				// Someone else was just a bit faster
				return nil
			}
			if problem != nil {
				return problem
			}
			log.Info("A webhook started recording in %s, transcription %s", roomName, started.UUID)
			return nil
		case genwebhook.WebhookVerb_STOP:
			// It already is
			return nil
		}
		return &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This room isn't being recorded", Field: new(genutil.Field_ROOM_UUID)}
	}

	state := map[genwebhook.WebhookVerb]gentranscription.RecordingState{
		genwebhook.WebhookVerb_START: gentranscription.RecordingState_RECORDING,
		genwebhook.WebhookVerb_PAUSE: gentranscription.RecordingState_PAUSED,
		genwebhook.WebhookVerb_STOP:  gentranscription.RecordingState_STOPPED,
	}[action.Verb]
	current, changed, problem := repository.ChangeRecordingState(ctx, db, active[index].UUID, state, time.Now())
	if problem != nil {
		return problem
	}
	if changed {
		log.Info("A webhook changed the recording in %s to %s, transcription %s", roomName, state, current.UUID)
	}
	return nil
}

func webhookToProto(w *webhook.DBWebhook) *genwebhook.Webhook {
	return w.ToProto(config.GetServerConfig().WebhookURL)
}

// makeWebhookUpdate makes a valid update from the fields of a request. Nil fields stay the
// same.
//
// # Returns
//
//   - webhook.Update:
//   - *genutil.ProblemList: Everything that is wrong with the fields. Nil if there were no problems.
func makeWebhookUpdate(ctx context.Context, db *mongo.Database, roomUUID *string, verb *genwebhook.WebhookVerb, state *genwebhook.WebhookState) (webhook.Update, *genutil.ProblemList) {
	update := webhook.Update{Verb: verb, State: state}
	var problems []*genutil.Problem
	if roomUUID != nil {
		if *roomUUID == "" {
			problems = append(problems, makeInvalidFieldProblem(genutil.Field_ROOM_UUID, "Required"))
		} else if parsed, problem := parseUUID(genutil.Field_ROOM_UUID, *roomUUID); problem != nil {
			problems = append(problems, problem)
		} else if _, problem := repository.FindRoomByUUID(ctx, db, parsed); problem != nil {
			problems = append(problems, problem)
		} else {
			update.RoomUUID = &parsed
		}
	}
	// 0 is the one that means unknown
	if verb != nil && (*verb == 0 || genwebhook.WebhookVerb_name[int32(*verb)] == "") {
		problems = append(problems, makeInvalidFieldProblem(genutil.Field_VERB, "Required"))
	}
	if state != nil && (*state == 0 || genwebhook.WebhookState_name[int32(*state)] == "") {
		problems = append(problems, makeInvalidFieldProblem(genutil.Field_STATE, "Required"))
	}
	if len(problems) > 0 {
		return webhook.Update{}, &genutil.ProblemList{Problems: problems}
	}
	return update, nil
}
