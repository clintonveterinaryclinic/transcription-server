package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/webhook"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
)

// TestCallWebhooks records a room with only HTTP requests, with a fake microphone and
// transcription-ai. Checks every action in every state, that the last text is saved after
// stopping, and what is saved about the calls.
//
// # Parameters
//
//   - t:
func TestCallWebhooks(t *testing.T) {
	db, ctx, admin := mongotest.NewDB(t), t.Context(), &user.DBUser{Username: "admin"}
	room.ApplyIndexes(ctx, db)
	transcription.ApplyIndexes(ctx, db)

	mic := microphonetest.Start(t, func(_ *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
		for number := 0; stream.Context().Err() == nil; number++ {
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: microphonetest.MakeChunk(number)}); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
		}
		return stream.Context().Err()
	}, nil)
	micUUID := uuid.New()
	server := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: mic.URL, Online: true, Microphones: []microphone.Microphone{{UUID: micUUID}}}
	if problem := repository.AddMicrophoneServer(ctx, db, server); problem != nil {
		t.Fatal(problem)
	}
	exam := room.DBRoom{UUID: uuid.New(), Name: "Exam 1", Microphone: &room.Microphone{ServerUUID: server.UUID, UUID: micUUID}}
	if problem := repository.AddRoom(ctx, db, exam); problem != nil {
		t.Fatal(problem)
	}
	recorder := recorder.New(db, aitest.Start(t).URL)
	runCtx, stopRecorder := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { recorder.Run(runCtx); close(ended) }()
	defer func() { stopRecorder(); <-ended }()

	httpServer := httptest.NewServer(New(db).Handler)
	defer httpServer.Close()
	request := func(method, path string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, httpServer.URL+path, strings.NewReader("{}"))
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	add := func(verb genwebhook.WebhookVerb) string {
		t.Helper()
		added := service.SvcAddWebhook(ctx, db, admin, &genwebhook.AddWebhookRequest{RoomUuid: exam.UUID.String(), Verb: verb}).GetWebhook()
		if added == nil {
			t.Fatalf("unable to add a webhook to %s", verb)
		}
		return added.Uuid
	}
	find := func(id string) *webhook.DBWebhook {
		t.Helper()
		found, problem := repository.FindWebhook(ctx, db, uuid.MustParse(id))
		if problem != nil {
			t.Fatal(problem)
		}
		return found
	}
	last := func() transcription.DBTranscription {
		t.Helper()
		all, problem := repository.GetLastTranscriptions(ctx, db)
		if problem != nil {
			t.Fatal(problem)
		}
		return all[exam.UUID]
	}

	start, pause, stop := add(genwebhook.WebhookVerb_START), add(genwebhook.WebhookVerb_PAUSE), add(genwebhook.WebhookVerb_STOP)
	const (
		none      = gentranscription.RecordingState_UNKNOWN_RECORDING_STATE
		recording = gentranscription.RecordingState_RECORDING
		paused    = gentranscription.RecordingState_PAUSED
		stopped   = gentranscription.RecordingState_STOPPED
	)
	for _, step := range []struct {
		name      string
		webhook   string
		want      int
		wantState gentranscription.RecordingState
	}{
		{"pause without a recording", pause, 409, none},
		{"stop without a recording", stop, 200, none},
		{"start", start, 200, recording},
		{"start twice", start, 200, recording},
		{"pause", pause, 200, paused},
		{"pause twice", pause, 200, paused},
		{"start after a pause", start, 200, recording},
	} {
		if got := request("POST", webhook.Path+step.webhook); got != step.want {
			t.Errorf("%s: got %d, want %d", step.name, got, step.want)
		}
		if got := last().State; got != step.wantState {
			t.Errorf("%s: the room is %s, want %s", step.name, got, step.wantState)
		}
	}
	first := last()
	if first.StartedBy != (transcription.User{Name: "a webhook"}) {
		t.Errorf("started by %+v", first.StartedBy)
	}

	microphonetest.Eventually(t, 5*time.Second, "someone talks", func() bool { draft, _ := recorder.Draft(first.UUID); return draft != nil })
	chunks := func() int {
		found, problem := repository.GetChunks(ctx, db, first.UUID, 0)
		if problem != nil {
			t.Fatal(problem)
		}
		return len(found)
	}
	before := chunks()
	if got := request("POST", webhook.Path+stop); got != 200 || last().State != stopped || last().UUID != first.UUID {
		t.Errorf("stop: got %d, and %+v", got, last())
	}
	microphonetest.Eventually(t, 5*time.Second, "the last text is saved after stopping", func() bool {
		return recorder.IsFinished(first.UUID) && chunks() > before
	})

	// What was saved
	call := find(pause).LastCall
	if call == nil || call.Problem != nil || call.RoomName != "Exam 1" || call.Action != (webhook.Action{RoomUUID: exam.UUID, Verb: genwebhook.WebhookVerb_PAUSE}) || time.Since(time.Unix(call.Time, 0)) > time.Minute {
		t.Errorf("the last call is %+v", call)
	}
	request("POST", webhook.Path+pause)
	if call := find(pause).LastCall; call.Problem == nil || *call.Problem != "This room isn't being recorded" {
		t.Errorf("the last call is %+v", call)
	}

	// Things that don't start anything
	other := add(genwebhook.WebhookVerb_START)
	service.SvcEditWebhook(ctx, db, admin, &genwebhook.EditWebhookRequest{WebhookUuid: other, State: new(genwebhook.WebhookState_DISABLED)})
	for name, call := range map[string]struct {
		method, path string
		want         int
	}{
		"disabled":     {"POST", webhook.Path + other, 409},
		"GET":          {"GET", webhook.Path + start, 405},
		"unknown":      {"POST", webhook.Path + uuid.NewString(), 404},
		"not a UUID":   {"POST", webhook.Path + "x", 404},
		"without UUID": {"POST", webhook.Path, 404},
		"another path": {"POST", "/", 404},
	} {
		if got := request(call.method, call.path); got != call.want {
			t.Errorf("%s: got %d, want %d", name, got, call.want)
		}
	}
	if find(other).LastCall != nil {
		t.Error("a call of a disabled webhook was saved")
	}
	if last().UUID != first.UUID {
		t.Error("something started recording")
	}

	if _, err := db.Collection(microphone.Collection).UpdateByID(ctx, server.UUID, bson.M{"$set": bson.M{"online": false}}); err != nil {
		t.Fatal(err)
	}
	if got := request("POST", webhook.Path+start); got != 409 || !strings.Contains(*find(start).LastCall.Problem, "offline") {
		t.Errorf("start without a microphone: got %d, and %+v", got, find(start).LastCall)
	}
	service.SvcDeleteRoom(ctx, db, admin, &genroom.DeleteRoomRequest{RoomUuid: exam.UUID.String()})
	if got := request("POST", webhook.Path+start); got != 404 || *find(start).LastCall.Problem != "Room not found" {
		t.Errorf("start in a deleted room: got %d, and %+v", got, find(start).LastCall)
	}
	service.SvcDeleteWebhook(ctx, db, admin, &genwebhook.DeleteWebhookRequest{WebhookUuid: start})
	if got := request("POST", webhook.Path+start); got != 404 {
		t.Errorf("deleted webhook: got %d", got)
	}
}
