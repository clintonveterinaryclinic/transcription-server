package service

import (
	"context"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
)

// TestChangeWebhooks checks adding, editing, and deleting webhooks, and the fields of the
// problems. Calling them is tested in the httpserver package.
//
// # Parameters
//
//   - t:
func TestChangeWebhooks(t *testing.T) {
	db, admin, ctx := mongotest.NewDB(t), &user.DBUser{Username: "admin"}, t.Context()
	var rooms []string
	for _, name := range []string{"Exam 1", "Exam 2"} {
		added := room.DBRoom{UUID: uuid.New(), Name: name}
		if problem := repository.AddRoom(ctx, db, added); problem != nil {
			t.Fatal(problem)
		}
		rooms = append(rooms, added.UUID.String())
	}
	const start, stop = genwebhook.WebhookVerb_START, genwebhook.WebhookVerb_STOP
	const active, disabled = genwebhook.WebhookState_ACTIVE, genwebhook.WebhookState_DISABLED
	add := func(roomUUID string, verb genwebhook.WebhookVerb) *genwebhook.AddWebhookResponse {
		return SvcAddWebhook(ctx, db, admin, &genwebhook.AddWebhookRequest{RoomUuid: roomUUID, Verb: verb})
	}
	edit := func(req *genwebhook.EditWebhookRequest) *genwebhook.EditWebhookResponse {
		return SvcEditWebhook(ctx, db, admin, req)
	}

	added := add(rooms[0], start).GetWebhook()
	if added.GetState() != active || added.GetAction().GetRoomUuid() != rooms[0] || added.GetAction().GetVerb() != start || added.LastCall != nil {
		t.Fatalf("got %v", added)
	}
	if want := "http://localhost:8084/webhook/" + added.Uuid; added.Url != want {
		t.Errorf("the URL is %s, want %s", added.Url, want)
	}
	if again := add(rooms[0], start).GetWebhook(); again == nil || again.Uuid == added.Uuid {
		t.Errorf("a second one for the same action: got %v", again)
	}

	id := added.Uuid
	checkFields(t, "nothing", add("", 0).GetProblems(), genutil.Field_ROOM_UUID, genutil.Field_VERB)
	checkFields(t, "unknown room and verb", add(uuid.NewString(), 99).GetProblems(), genutil.Field_ROOM_UUID, genutil.Field_VERB)
	checkFields(t, "edit: invalid UUID", edit(&genwebhook.EditWebhookRequest{WebhookUuid: "x"}).GetProblems(), genutil.Field_WEBHOOK_UUID)
	checkFields(t, "edit: unknown", edit(&genwebhook.EditWebhookRequest{WebhookUuid: uuid.NewString(), State: new(active)}).GetProblems(), genutil.Field_WEBHOOK_UUID)
	checkFields(t, "edit: everything", edit(&genwebhook.EditWebhookRequest{
		WebhookUuid: id, RoomUuid: new("x"), Verb: new(genwebhook.WebhookVerb(0)), State: new(genwebhook.WebhookState(9)),
	}).GetProblems(), genutil.Field_ROOM_UUID, genutil.Field_VERB, genutil.Field_STATE)

	// Only changes what is sent
	for _, step := range []struct {
		name  string
		req   *genwebhook.EditWebhookRequest
		room  string
		verb  genwebhook.WebhookVerb
		state genwebhook.WebhookState
	}{
		{"room", &genwebhook.EditWebhookRequest{RoomUuid: &rooms[1]}, rooms[1], start, active},
		{"verb", &genwebhook.EditWebhookRequest{Verb: new(stop)}, rooms[1], stop, active},
		{"state", &genwebhook.EditWebhookRequest{State: new(disabled)}, rooms[1], stop, disabled},
		{"nothing", &genwebhook.EditWebhookRequest{}, rooms[1], stop, disabled},
	} {
		step.req.WebhookUuid = id
		got := edit(step.req).GetWebhook()
		if got.GetUuid() != id || got.GetAction().GetRoomUuid() != step.room || got.GetAction().GetVerb() != step.verb || got.GetState() != step.state {
			t.Errorf("edit %s: got %v", step.name, got)
		}
	}

	remove := func(ctx context.Context, id string) *genutil.Problem {
		return SvcDeleteWebhook(ctx, db, admin, &genwebhook.DeleteWebhookRequest{WebhookUuid: id}).GetProblem()
	}
	if problem := remove(ctx, id); problem != nil {
		t.Errorf("delete: %v", problem)
	}
	for _, id := range []string{id, "x"} {
		if got := remove(ctx, id); got.GetField() != genutil.Field_WEBHOOK_UUID {
			t.Errorf("delete %s: got %v", id, got)
		}
	}
	if left, _ := repository.GetWebhooks(ctx, db); len(left) != 1 {
		t.Errorf("%d are left in the database, want 1", len(left))
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got := remove(canceled, id); got.GetProblemType() != genutil.ProblemType_SERVER_ERROR {
		t.Errorf("without a database: got %v", got)
	}
}

// TestWatchWebhooks checks that changes and calls are sent, and that it ends when the
// user isn't an admin anymore
//
// # Parameters
//
//   - t:
func TestWatchWebhooks(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Unix() + 60}
	admin := user.DBUser{UUID: uuid.New(), Username: "admin", State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_ADMIN), Sessions: []user.Session{session}}
	if problems := repository.RegisterUser(ctx, db, admin); problems != nil {
		t.Fatal(problems)
	}
	exam := room.DBRoom{UUID: uuid.New(), Name: "Exam 1"}
	if problem := repository.AddRoom(ctx, db, exam); problem != nil {
		t.Fatal(problem)
	}

	responses, ended := make(chan *genwebhook.WatchWebhooksResponse, 10), make(chan error, 1)
	go func() {
		ended <- SvcWatchWebhooks(ctx, db, &admin, withToken, func(response *genwebhook.WatchWebhooksResponse) error {
			responses <- response
			return nil
		})
	}()
	next := func(name string, isRight func([]*genwebhook.Webhook) bool) {
		t.Helper()
		select {
		case response := <-responses:
			if !isRight(response.Webhooks) {
				t.Errorf("%s: got %v", name, response)
			}
		case <-ctx.Done():
			t.Fatalf("%s: nothing was sent", name)
		}
	}
	next("at the start", func(all []*genwebhook.Webhook) bool { return len(all) == 0 })
	added := SvcAddWebhook(ctx, db, &admin, &genwebhook.AddWebhookRequest{RoomUuid: exam.UUID.String(), Verb: genwebhook.WebhookVerb_PAUSE}).GetWebhook()
	next("added", func(all []*genwebhook.Webhook) bool { return len(all) == 1 && all[0].LastCall == nil })
	SvcCallWebhook(ctx, db, added.GetUuid())
	next("called", func(all []*genwebhook.Webhook) bool {
		return len(all) == 1 && all[0].LastCall.GetRoomName() == "Exam 1" && all[0].LastCall.GetProblem() != ""
	})

	if _, err := db.Collection(user.Collection).UpdateByID(ctx, admin.UUID, bson.M{"$set": bson.M{"privileges": genuser.Privileges_DOCTOR}}); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; status.Code(err) != codes.PermissionDenied {
		t.Errorf("not an admin anymore: got %v", err)
	}
}
