package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

const (
	recording = gentranscription.RecordingState_RECORDING
	paused    = gentranscription.RecordingState_PAUSED
	stopped   = gentranscription.RecordingState_STOPPED
)

// TestChangeRecording checks starting, pausing, resuming, and stopping, and when that
// isn't possible
//
// # Parameters
//
//   - t:
func TestChangeRecording(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	room.ApplyIndexes(ctx, db)
	transcription.ApplyIndexes(ctx, db)
	staff := &user.DBUser{UUID: uuid.New(), Username: "neo", FirstName: "Thomas", LastName: "Anderson"}
	server := addMicrophoneServer(t, db, 6)

	addRoom := func(name string, mic *room.Microphone) string {
		added := room.DBRoom{UUID: uuid.New(), Name: name, Microphone: mic}
		if problem := repository.AddRoom(ctx, db, added); problem != nil {
			t.Fatal(problem)
		}
		return added.UUID.String()
	}
	start := func(roomUUID string) (*transcription.DBTranscription, *genutil.Problem) {
		return SvcStartRecording(ctx, db, staff, &gentranscription.StartRecordingRequest{RoomUuid: roomUUID})
	}
	check := func(name string, problem *genutil.Problem, message string) {
		t.Helper()
		if !strings.Contains(problem.GetMessage(), message) || (problem == nil) != (message == "") {
			t.Errorf("%s: got %v, want %q", name, problem, message)
		}
	}

	exam := addRoom("Exam 1", &room.Microphone{ServerUUID: server.UUID, UUID: server.Microphones[0].UUID})
	_, problem := start(exam)
	check("offline", problem, "offline")
	if _, err := db.Collection(microphone.Collection).UpdateByID(ctx, server.UUID, bson.M{"$set": bson.M{"online": true}}); err != nil {
		t.Fatal(err)
	}
	_, problem = start("x")
	check("invalid UUID", problem, "UUID")
	_, problem = start(uuid.NewString())
	check("no room", problem, "Room not found")
	_, problem = start(addRoom("Kennel", nil))
	check("no microphone", problem, "doesn't have a microphone")
	_, problem = start(addRoom("Lobby", &room.Microphone{ServerUUID: server.UUID, UUID: uuid.New()}))
	check("unplugged", problem, "isn't plugged in")

	first, problem := start(exam)
	check("start", problem, "")
	if first.RoomName != "Exam 1" || first.StartedBy.Name != "Thomas Anderson" || first.ToProto().StartedByUsername != "neo" || first.State != recording || first.ResumedMs == nil {
		t.Errorf("started %+v", first)
	}
	_, problem = start(exam)
	check("twice", problem, "already being recorded")
	if problem := SvcDeleteRoom(ctx, db, staff, &genroom.DeleteRoomRequest{RoomUuid: exam}).GetProblem(); !strings.Contains(problem.GetMessage(), "being recorded") {
		t.Errorf("deleted a room that is being recorded: %v", problem)
	}

	change := func(state gentranscription.RecordingState) (*transcription.DBTranscription, *genutil.Problem) {
		return SvcChangeRecording(ctx, db, staff, first.UUID.String(), state)
	}
	time.Sleep(50 * time.Millisecond)
	onPause, problem := change(paused)
	check("pause", problem, "")
	if onPause.State != paused || onPause.LengthMs < 50 || onPause.LengthMs > 5000 || onPause.ResumedMs != nil {
		t.Errorf("paused %+v", onPause)
	}
	_, problem = start(exam)
	check("while paused", problem, "already being recorded")
	again, problem := change(paused)
	check("pause twice", problem, "")
	if again.LengthMs != onPause.LengthMs {
		t.Errorf("pausing twice changed the length from %d to %d", onPause.LengthMs, again.LengthMs)
	}
	resumed, problem := change(recording)
	check("resume", problem, "")
	if resumed.State != recording || resumed.LengthMs != onPause.LengthMs || resumed.ResumedMs == nil {
		t.Errorf("resumed %+v", resumed)
	}
	_, problem = change(paused)
	check("pause again", problem, "")
	ended, problem := change(stopped)
	check("stop", problem, "")
	if ended.State != stopped || ended.Stopped == nil || ended.LengthMs < onPause.LengthMs {
		t.Errorf("stopped %+v", ended)
	}
	_, problem = change(recording)
	check("resume after stopping", problem, "already stopped")
	_, problem = SvcChangeRecording(ctx, db, staff, uuid.NewString(), paused)
	check("no transcription", problem, "not found")

	second, problem := start(exam)
	check("start again", problem, "")
	for number := range 3 {
		_, problem = start(addRoom("Extra "+string(rune('1'+number)), &room.Microphone{ServerUUID: server.UUID, UUID: server.Microphones[number+1].UUID}))
		check("more rooms", problem, "")
	}
	_, problem = start(addRoom("Extra 4", &room.Microphone{ServerUUID: server.UUID, UUID: server.Microphones[4].UUID}))
	check("too many", problem, "Too many rooms")

	// Pages
	page := func(before *string) *gentranscription.TranscriptionList {
		response := SvcGetTranscriptions(ctx, db, &gentranscription.GetTranscriptionsRequest{BeforeUuid: before})
		if response.GetProblems() != nil {
			t.Fatal(response.GetProblems())
		}
		return response.GetTranscriptions()
	}
	for number := range transcriptionsPageSize {
		old := transcription.DBTranscription{UUID: uuid.New(), RoomUUID: uuid.New(), State: stopped, Started: int64(number / 3), Chunks: []transcription.Chunk{}}
		if problem := repository.AddTranscription(ctx, db, old); problem != nil {
			t.Fatal(problem)
		}
	}
	newest := page(nil)
	oldest := page(&newest.Transcriptions[len(newest.Transcriptions)-1].Uuid)
	seen := map[string]bool{}
	for _, current := range append(newest.Transcriptions, oldest.Transcriptions...) {
		seen[current.Uuid] = true
	}
	if len(newest.Transcriptions) != transcriptionsPageSize || !newest.HasMore || oldest.HasMore || len(seen) != transcriptionsPageSize+5 {
		t.Errorf("got %d and %d, %d different ones", len(newest.Transcriptions), len(oldest.Transcriptions), len(seen))
	}
	if !seen[second.UUID.String()] || !seen[first.UUID.String()] {
		t.Error("a transcription is missing")
	}
}

// TestWatchTranscription checks that text arrives once and in order with the drafts, that
// rooms show what is recorded, and everything that ends the stream
//
// # Parameters
//
//   - t:
func TestWatchTranscription(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	transcription.ApplyIndexes(ctx, db)
	mic := microphonetest.Start(t, microphonetest.StreamChunks(40*time.Millisecond), nil)
	recorder := recorder.New(db, aitest.Start(t).URL)
	runCtx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { recorder.Run(runCtx); close(ended) }()
	defer func() { stop(); <-ended }()

	server, listener := addFakeServer(t, db, mic), addListener(t, db, time.Minute)
	dbRoom := room.DBRoom{UUID: uuid.New(), Name: "Exam 1"}
	if problem := repository.AddRoom(ctx, db, dbRoom); problem != nil {
		t.Fatal(problem)
	}
	added := transcription.DBTranscription{
		UUID: uuid.New(), RoomUUID: dbRoom.UUID, RoomName: dbRoom.Name, State: recording, ResumedMs: new(time.Now().UnixMilli()),
		Microphone: room.Microphone{ServerUUID: server.UUID, UUID: uuid.New()},
		Chunks:     []transcription.Chunk{{TimeDiffMs: 0, Text: "one"}, {TimeDiffMs: 1, Text: "two"}},
	}
	if problem := repository.AddTranscription(ctx, db, added); problem != nil {
		t.Fatal(problem)
	}
	change := func(state gentranscription.RecordingState) {
		if _, _, problem := repository.ChangeRecordingState(ctx, db, added.UUID, state, time.Now()); problem != nil {
			t.Error(problem)
		}
	}

	rooms := make(chan *genroom.WatchRoomsResponse, 100)
	go SvcWatchRooms(ctx, db, listener, withToken, func(response *genroom.WatchRoomsResponse) error { rooms <- response; return nil })
	roomIs := func(state gentranscription.RecordingState) {
		t.Helper()
		for {
			select {
			case response := <-rooms:
				if response.Rooms[0].GetTranscription().GetState() == state {
					return
				}
			case <-ctx.Done():
				t.Fatalf("the room never became %s", state)
			}
		}
	}
	roomIs(recording)

	var text []string
	drafts, sent := 0, 0
	err := SvcWatchTranscription(ctx, db, recorder, listener, withToken, &gentranscription.WatchTranscriptionRequest{TranscriptionUuid: added.UUID.String()}, func(response *gentranscription.WatchTranscriptionResponse) error {
		if sent++; sent == 1 && len(response.NewChunks) != 2 {
			t.Errorf("the first response has %d chunks, want all of them", len(response.NewChunks))
		}
		for _, chunk := range response.NewChunks {
			text = append(text, chunk.Text)
		}
		if response.Draft != nil {
			if drafts++; drafts == 3 {
				go change(paused)
			}
		}
		if len(text) == 3 && response.Transcription.State == paused && response.Draft == nil {
			go change(stopped)
		}
		if response.Transcription.State == stopped {
			roomIs(stopped)
			// Doesn't end by itself
			go db.Collection(user.Collection).UpdateByID(ctx, listener.UUID, bson.M{"$set": bson.M{"privileges": genuser.Privileges_GUEST}})
		}
		return nil
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("ended with %v", err)
	}
	if got := strings.Join(text, ","); got != "one,two,final" || drafts < 3 {
		t.Errorf("got %q and %d drafts", got, drafts)
	}

	staff := addListener(t, db, time.Minute)
	watch := func(id string) error {
		return SvcWatchTranscription(ctx, db, recorder, staff, withToken, &gentranscription.WatchTranscriptionRequest{TranscriptionUuid: id},
			func(*gentranscription.WatchTranscriptionResponse) error { return status.Error(codes.Canceled, "") })
	}
	for id, want := range map[string]codes.Code{"x": codes.InvalidArgument, uuid.NewString(): codes.NotFound, added.UUID.String(): codes.Canceled} {
		if err := watch(id); status.Code(err) != want {
			t.Errorf("%q: ended with %v, want %s", id, err, want)
		}
	}
}
