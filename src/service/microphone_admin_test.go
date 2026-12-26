package service

import (
	"context"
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

	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestChangeMicrophoneServers checks adding and editing microphone servers, and the
// fields of the problems
//
// # Parameters
//
//   - t:
func TestChangeMicrophoneServers(t *testing.T) {
	db := mongotest.NewDB(t)
	microphone.ApplyIndexes(t.Context(), db)
	ctx, admin := t.Context(), &user.DBUser{Username: "admin"}
	add := func(name, url string) *genmicrophone.AddMicrophoneServerResponse {
		return SvcAddMicrophoneServer(ctx, db, admin, &genmicrophone.AddMicrophoneServerRequest{Name: name, Url: url})
	}
	edit := func(id string, name, url *string) *genmicrophone.EditMicrophoneServerResponse {
		return SvcEditMicrophoneServer(ctx, db, admin, &genmicrophone.EditMicrophoneServerRequest{MicrophoneServerUuid: id, Name: name, Url: url})
	}

	front := add(" Front ", "HTTP://10.0.0.1:50051/").GetMicrophoneServer()
	if front.GetName() != "Front" || front.GetUrl() != "http://10.0.0.1:50051" || front.GetOnline() {
		t.Fatalf("got %v", front)
	}
	if back := add("Back", "https://back.example.com"); back.GetMicrophoneServer() == nil {
		t.Fatal(back)
	}

	checkFields(t, "blank", add(" ", "").GetProblems(), genutil.Field_NAME, genutil.Field_URL)
	checkFields(t, "name taken", add("Front", "http://10.0.0.2").GetProblems(), genutil.Field_NAME)
	checkFields(t, "URL taken", add("Middle", "http://10.0.0.1:50051").GetProblems(), genutil.Field_URL)

	id := front.Uuid
	checkFields(t, "edit: blank", edit(id, new(""), new("")).GetProblems(), genutil.Field_NAME, genutil.Field_URL)
	checkFields(t, "edit: name taken", edit(id, new("Back"), nil).GetProblems(), genutil.Field_NAME)
	checkFields(t, "edit: URL taken", edit(id, nil, new("https://back.example.com:443")).GetProblems(), genutil.Field_URL)
	checkFields(t, "edit: invalid UUID", edit("x", nil, nil).GetProblems(), genutil.Field_MICROPHONE_SERVER_UUID)
	checkFields(t, "edit: unknown", edit(uuid.NewString(), new("Middle"), nil).GetProblems(), genutil.Field_MICROPHONE_SERVER_UUID)

	// Only changes what is sent, and only another URL makes it offline
	mics := []microphone.Microphone{{UUID: uuid.New(), Port: "usb-1", Name: "Blue Yeti", Settings: &microphone.Settings{GainDB: 1.5, HighPassHz: 80}}}
	for _, step := range []struct {
		name, wantName, wantURL string
		newName, newURL         *string
		wantOnline              bool
	}{
		{"nothing", "Front", "http://10.0.0.1:50051", nil, nil, true},
		{"name", "$name", "http://10.0.0.1:50051", new("$name"), nil, true},
		{"same URL", "$name", "http://10.0.0.1:50051", nil, new("http://10.0.0.1:50051"), true},
		{"URL", "$name", "http://10.0.0.3", nil, new("http://10.0.0.3"), false},
	} {
		if problem := repository.SaveMicrophones(ctx, db, uuid.MustParse(id), "http://10.0.0.1:50051", mics); problem != nil {
			t.Fatal(problem)
		}
		got := edit(id, step.newName, step.newURL).GetMicrophoneServer()
		if got.GetName() != step.wantName || got.GetUrl() != step.wantURL || got.GetOnline() != step.wantOnline {
			t.Errorf("edit %s: got %v", step.name, got)
		}
		if len(got.GetMicrophones()) != 1 || got.Microphones[0].Name != "Blue Yeti" || got.Microphones[0].GetSettings().GetGainDb() != 1.5 {
			t.Errorf("edit %s: got microphones %v", step.name, got.GetMicrophones())
		}
	}

	// What the old URL sent too late is ignored
	if problem := repository.SaveMicrophones(ctx, db, uuid.MustParse(id), "http://10.0.0.1:50051", nil); problem != nil {
		t.Fatal(problem)
	}
	if got := edit(id, nil, nil).GetMicrophoneServer(); got.GetOnline() || len(got.GetMicrophones()) != 1 {
		t.Errorf("saved the microphones of the old URL: %v", got)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for name, problems := range map[string]*genutil.ProblemList{
		"add":  SvcAddMicrophoneServer(canceled, db, admin, &genmicrophone.AddMicrophoneServerRequest{Name: "A", Url: "http://a"}).GetProblems(),
		"edit": SvcEditMicrophoneServer(canceled, db, admin, &genmicrophone.EditMicrophoneServerRequest{MicrophoneServerUuid: id}).GetProblems(),
	} {
		if len(problems.GetProblems()) != 1 || problems.Problems[0].GetProblemType() != genutil.ProblemType_SERVER_ERROR {
			t.Errorf("%s without a database: got %v", name, problems)
		}
	}
}

// getRoomMicrophones gets the UUID of the microphone in every room, by the name of
// the room. Empty if it doesn't have one.
func getRoomMicrophones(t *testing.T, db *mongo.Database) map[string]string {
	t.Helper()
	rooms, problem := repository.GetRooms(t.Context(), db)
	if problem != nil {
		t.Fatal(problem)
	}
	got := map[string]string{}
	for _, dbRoom := range rooms {
		got[dbRoom.Name] = dbRoom.ToProto().GetMicrophone().GetMicrophoneUuid()
	}
	return got
}

// TestDeleteMicrophoneServer checks that its microphones are removed from the rooms,
// and that the other rooms keep theirs
//
// # Parameters
//
//   - t:
func TestDeleteMicrophoneServer(t *testing.T) {
	db := mongotest.NewDB(t)
	room.ApplyIndexes(t.Context(), db)
	ctx, admin := t.Context(), &user.DBUser{Username: "admin"}

	server := addMicrophoneServer(t, db, 2)
	other := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Back", URL: "http://10.0.0.2", Microphones: []microphone.Microphone{{UUID: uuid.New()}}}
	if problem := repository.AddMicrophoneServer(ctx, db, other); problem != nil {
		t.Fatal(problem)
	}
	add := func(name string, server microphone.DBMicrophoneServer, index int) {
		added := SvcAddRoom(ctx, db, admin, &genroom.AddRoomRequest{Name: name, Microphone: &genroom.RoomMicrophone{
			MicrophoneServerUuid: server.UUID.String(), MicrophoneUuid: server.Microphones[index].UUID.String()}})
		if added.GetRoom().GetMicrophone() == nil {
			t.Fatal(added)
		}
	}
	add("Exam 1", server, 0)
	add("Exam 2", server, 1)
	add("Exam 3", other, 0)

	remove := func(id string) *genutil.Problem {
		return SvcDeleteMicrophoneServer(ctx, db, admin, &genmicrophone.DeleteMicrophoneServerRequest{MicrophoneServerUuid: id}).GetProblem()
	}
	if problem := remove(server.UUID.String()); problem != nil {
		t.Errorf("delete: %v", problem)
	}
	got := getRoomMicrophones(t, db)
	if len(got) != 3 || got["Exam 1"] != "" || got["Exam 2"] != "" || got["Exam 3"] != other.Microphones[0].UUID.String() {
		t.Errorf("got rooms with %v", got)
	}
	if left, problem := repository.GetMicrophoneServers(ctx, db); problem != nil || len(left) != 1 || left[0].UUID != other.UUID {
		t.Errorf("got %v, %v", left, problem)
	}
	for _, id := range []string{server.UUID.String(), "x"} {
		if problem := remove(id); problem.GetField() != genutil.Field_MICROPHONE_SERVER_UUID {
			t.Errorf("delete %s: got %v", id, problem)
		}
	}

	// A room that was saved after its microphone server was deleted
	late := room.DBRoom{UUID: uuid.New(), Name: "Exam 4", Microphone: &room.Microphone{ServerUUID: server.UUID, UUID: uuid.New()}}
	if problem := repository.AddRoom(ctx, db, late); problem != nil {
		t.Fatal(problem)
	}
	removeDeletedMicrophone(ctx, db, &late)
	if got := getRoomMicrophones(t, db); late.Microphone != nil || got["Exam 4"] != "" || got["Exam 3"] == "" {
		t.Errorf("late room: got %v, and rooms with %v", late.Microphone, got)
	}
}

// TestWatchMicrophoneServers checks that every change is sent, and that the stream
// ends when the user isn't an admin anymore
//
// # Parameters
//
//   - t:
func TestWatchMicrophoneServers(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Unix() + 60}
	neo := user.DBUser{UUID: uuid.New(), Username: "neo", State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_ADMIN), Sessions: []user.Session{session}}
	if problems := repository.RegisterUser(ctx, db, neo); problems != nil {
		t.Fatal(problems)
	}
	server := addMicrophoneServer(t, db, 1)

	step := 0
	err := SvcWatchMicrophoneServers(ctx, db, &neo, withToken, func(response *genmicrophone.WatchMicrophoneServersResponse) error {
		step++
		servers := response.MicrophoneServers
		if len(servers) != 1 {
			t.Fatalf("step %d: got %v", step, servers)
		}
		// Every step makes the change that the next one should see
		switch got := servers[0]; step {
		case 1:
			if got.Online || len(got.Microphones) != 1 {
				t.Errorf("got %v", got)
			}
			repository.SaveMicrophones(ctx, db, server.UUID, server.URL, []microphone.Microphone{})
		case 2:
			if !got.Online || len(got.Microphones) != 0 {
				t.Errorf("after saving the microphones: got %v", got)
			}
			repository.SetMicrophoneServerOffline(ctx, db, server.UUID, server.URL)
		case 3:
			if got.Online {
				t.Errorf("after going offline: got %v", got)
			}
			// Not with UpdateUserPrivileges, that refuses to lower an admin
			if _, err := db.Collection(user.Collection).UpdateOne(ctx, bson.M{"_id": neo.UUID}, bson.M{"$set": bson.M{"privileges": genuser.Privileges_DOCTOR}}); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if status.Code(err) != codes.PermissionDenied || step != 3 {
		t.Errorf("ended after %d steps with %v", step, err)
	}
}
