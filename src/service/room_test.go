package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// checkFields fails the test unless there is a problem with each of these fields,
// in this order. NO_FIELD is a problem without one.
func checkFields(t *testing.T, name string, problems *genutil.ProblemList, want ...genutil.Field) {
	t.Helper()
	var got []genutil.Field
	for _, problem := range problems.GetProblems() {
		got = append(got, problem.GetField())
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %v, want problems with %v", name, problems, want)
	}
}

// addMicrophoneServer saves a microphone server with this many microphones
func addMicrophoneServer(t *testing.T, db *mongo.Database, count int) microphone.DBMicrophoneServer {
	t.Helper()
	server := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: "http://10.0.0.1:50051"}
	for range count {
		server.Microphones = append(server.Microphones, microphone.Microphone{UUID: uuid.New(), Name: "Blue Yeti"})
	}
	if _, err := db.Collection(microphone.Collection).InsertOne(t.Context(), server); err != nil {
		t.Fatal(err)
	}
	return server
}

// TestChangeRooms checks adding, editing, and deleting rooms, and the fields of
// the problems
//
// # Parameters
//
//   - t:
func TestChangeRooms(t *testing.T) {
	db, admin, ctx := mongotest.NewDB(t), &user.DBUser{Username: "admin"}, t.Context()
	room.ApplyIndexes(ctx, db)
	server := addMicrophoneServer(t, db, 2)
	mic := func(server, mic uuid.UUID) *genroom.RoomMicrophone {
		return &genroom.RoomMicrophone{MicrophoneServerUuid: server.String(), MicrophoneUuid: mic.String()}
	}
	first, second := mic(server.UUID, server.Microphones[0].UUID), mic(server.UUID, server.Microphones[1].UUID)
	add := func(name string, microphone *genroom.RoomMicrophone) *genroom.AddRoomResponse {
		return SvcAddRoom(ctx, db, admin, &genroom.AddRoomRequest{Name: name, Microphone: microphone})
	}
	edit := func(req *genroom.EditRoomRequest) *genroom.EditRoomResponse { return SvcEditRoom(ctx, db, admin, req) }

	exam1 := add(" Exam 1 ", first).GetRoom()
	if exam1.GetName() != "Exam 1" || exam1.GetMicrophone().GetMicrophoneUuid() != first.MicrophoneUuid {
		t.Fatalf("got %v", exam1)
	}
	exam2 := add("Exam 2", nil).GetRoom()
	if exam2 == nil || exam2.Microphone != nil {
		t.Fatalf("got %v", exam2)
	}

	checkFields(t, "blank name and invalid microphone", add(" ", &genroom.RoomMicrophone{MicrophoneUuid: "x"}).GetProblems(),
		genutil.Field_NAME, genutil.Field_MICROPHONE_SERVER_UUID, genutil.Field_MICROPHONE_UUID)
	checkFields(t, "name taken", add("Exam 1", nil).GetProblems(), genutil.Field_NAME)
	checkFields(t, "microphone taken", add("Exam 3", first).GetProblems(), genutil.Field_MICROPHONE_UUID)
	checkFields(t, "unknown server", add("Exam 3", mic(uuid.New(), uuid.New())).GetProblems(), genutil.Field_MICROPHONE_SERVER_UUID)
	checkFields(t, "unknown microphone", add("Exam 3", mic(server.UUID, uuid.New())).GetProblems(), genutil.Field_MICROPHONE_UUID)

	id := exam2.Uuid
	checkFields(t, "edit: blank name", edit(&genroom.EditRoomRequest{RoomUuid: id, Name: new("")}).GetProblems(), genutil.Field_NAME)
	checkFields(t, "edit: name taken", edit(&genroom.EditRoomRequest{RoomUuid: id, Name: new("Exam 1")}).GetProblems(), genutil.Field_NAME)
	checkFields(t, "edit: microphone taken", edit(&genroom.EditRoomRequest{RoomUuid: id, Microphone: first}).GetProblems(), genutil.Field_MICROPHONE_UUID)
	checkFields(t, "edit: invalid UUID", edit(&genroom.EditRoomRequest{RoomUuid: "x"}).GetProblems(), genutil.Field_ROOM_UUID)
	checkFields(t, "edit: unknown room", edit(&genroom.EditRoomRequest{RoomUuid: uuid.NewString(), Name: new("Exam 9")}).GetProblems(), genutil.Field_ROOM_UUID)

	// Only changes what is sent
	for _, step := range []struct {
		name     string
		req      *genroom.EditRoomRequest
		wantName string
		wantMic  string
	}{
		{"microphone", &genroom.EditRoomRequest{RoomUuid: id, Microphone: second}, "Exam 2", second.MicrophoneUuid},
		{"name", &genroom.EditRoomRequest{RoomUuid: id, Name: new("Surgery")}, "Surgery", second.MicrophoneUuid},
		{"same name", &genroom.EditRoomRequest{RoomUuid: id, Name: new("Surgery")}, "Surgery", second.MicrophoneUuid},
		{"nothing", &genroom.EditRoomRequest{RoomUuid: id}, "Surgery", second.MicrophoneUuid},
		{"remove microphone", &genroom.EditRoomRequest{RoomUuid: id, Microphone: &genroom.RoomMicrophone{}}, "Surgery", ""},
	} {
		got := edit(step.req).GetRoom()
		if got.GetName() != step.wantName || got.GetMicrophone().GetMicrophoneUuid() != step.wantMic {
			t.Errorf("edit %s: got %v", step.name, got)
		}
	}

	remove := func(id string) genutil.Field {
		return SvcDeleteRoom(ctx, db, admin, &genroom.DeleteRoomRequest{RoomUuid: id}).GetProblem().GetField()
	}
	if got := SvcDeleteRoom(ctx, db, admin, &genroom.DeleteRoomRequest{RoomUuid: exam1.Uuid}); got.Problem != nil {
		t.Errorf("delete: %v", got)
	}
	for _, id := range []string{exam1.Uuid, "x"} {
		if got := remove(id); got != genutil.Field_ROOM_UUID {
			t.Errorf("delete %s: got a problem with %s", id, got)
		}
	}
	// Nobody uses it anymore
	if got := add("Exam 1", first); got.GetRoom() == nil {
		t.Errorf("name and microphone of a deleted room: %v", got)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for name, problems := range map[string]*genutil.ProblemList{
		"add":  SvcAddRoom(canceled, db, admin, &genroom.AddRoomRequest{Name: "Lobby"}).GetProblems(),
		"edit": SvcEditRoom(canceled, db, admin, &genroom.EditRoomRequest{RoomUuid: id, Name: new("Lobby")}).GetProblems(),
		"delete": {Problems: []*genutil.Problem{
			SvcDeleteRoom(canceled, db, admin, &genroom.DeleteRoomRequest{RoomUuid: id}).GetProblem()}},
	} {
		if len(problems.GetProblems()) != 1 || problems.Problems[0].GetProblemType() != genutil.ProblemType_SERVER_ERROR {
			t.Errorf("%s without a database: got %v", name, problems)
		}
	}
}

// TestWatchRooms checks that every change to the rooms is sent, nothing else is,
// and that the stream ends when the user is logged out
//
// # Parameters
//
//   - t:
func TestWatchRooms(t *testing.T) {
	db := mongotest.NewDB(t)
	room.ApplyIndexes(t.Context(), db)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Unix() + 60}
	neo := user.DBUser{UUID: uuid.New(), Username: "neo", State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_STAFF), Sessions: []user.Session{session}}
	if problems := repository.RegisterUser(ctx, db, neo); problems != nil {
		t.Fatal(problems)
	}

	add := func(name string) *genroom.Room {
		added := SvcAddRoom(ctx, db, &neo, &genroom.AddRoomRequest{Name: name})
		if added.GetRoom() == nil {
			t.Fatal(added)
		}
		return added.GetRoom()
	}
	exam10 := add("Exam 10")

	step := 0
	err := SvcWatchRooms(ctx, db, &neo, withToken, func(response *genroom.WatchRoomsResponse) error {
		var got []string
		for _, sent := range response.Rooms {
			got = append(got, sent.Name)
		}
		want := [][]string{{"Exam 10"}, {"Exam 2", "Exam 10"}, {"Exam 2", "Surgery"}, {"Exam 2"}}
		if step >= len(want) || !slices.Equal(got, want[step]) {
			t.Fatalf("step %d: got %q", step, got)
		}

		// Every step makes the change that the next one should see
		switch step {
		case 0:
			add("Exam 2")
		case 1:
			// Changes to the user aren't sent
			if _, err := db.Collection(user.Collection).UpdateOne(ctx, bson.M{"_id": neo.UUID}, bson.M{"$set": bson.M{"first_name": "Thomas"}}); err != nil {
				t.Fatal(err)
			}
			checkFields(t, "edit", SvcEditRoom(ctx, db, &neo, &genroom.EditRoomRequest{RoomUuid: exam10.Uuid, Name: new("Surgery")}).GetProblems())
		case 2:
			SvcDeleteRoom(ctx, db, &neo, &genroom.DeleteRoomRequest{RoomUuid: exam10.Uuid})
		case 3:
			if problem := repository.RemoveAllSessions(ctx, db, neo.UUID); problem != nil {
				t.Fatal(problem)
			}
		}
		step++
		return nil
	})
	if status.Code(err) != codes.Unauthenticated || step != 4 {
		t.Errorf("ended after %d steps with %v", step, err)
	}
}

// TestWatchRoomsPrivileges checks that the stream ends when the privileges of the
// user are lowered below STAFF, but not when they stay high enough
//
// # Parameters
//
//   - t:
func TestWatchRoomsPrivileges(t *testing.T) {
	db := mongotest.NewDB(t)
	room.ApplyIndexes(t.Context(), db)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Unix() + 60}
	neo := user.DBUser{UUID: uuid.New(), Username: "neo", State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_DOCTOR), Sessions: []user.Session{session}}
	if problems := repository.RegisterUser(ctx, db, neo); problems != nil {
		t.Fatal(problems)
	}
	lowerTo := func(privileges genuser.Privileges) {
		if _, problem := repository.UpdateUserPrivileges(ctx, db, neo.UUID, privileges); problem != nil {
			t.Fatal(problem)
		}
	}

	sent := 0
	err := SvcWatchRooms(ctx, db, &neo, withToken, func(*genroom.WatchRoomsResponse) error {
		sent++
		switch sent {
		case 1:
			// Still allowed, so the new room has to be sent
			lowerTo(genuser.Privileges_STAFF)
			if added := SvcAddRoom(ctx, db, &neo, &genroom.AddRoomRequest{Name: "Exam 1"}); added.GetRoom() == nil {
				t.Fatal(added)
			}
		case 2:
			lowerTo(genuser.Privileges_GUEST)
		}
		return nil
	})
	if status.Code(err) != codes.PermissionDenied || sent != 2 {
		t.Errorf("ended after sending %d times with %v", sent, err)
	}
}
