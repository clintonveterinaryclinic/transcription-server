package repository

import (
	"reflect"
	"testing"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// insert saves a document, and checks if it was refused as a duplicate
//
// # Parameters
//
//   - t:
//   - db:
//   - collection:
//   - name: What is being tested
//   - document:
//   - duplicate: If it should be refused
func insert(t *testing.T, db *mongo.Database, collection, name string, document any, duplicate bool) {
	t.Helper()
	_, err := db.Collection(collection).InsertOne(t.Context(), document)
	if err != nil && !mongo.IsDuplicateKeyError(err) {
		t.Fatalf("%s: %v", name, err)
	}
	if got := err != nil; got != duplicate {
		t.Errorf("%s: refused as a duplicate is %v, want %v", name, got, duplicate)
	}
}

// TestRoomIndexes checks that names are unique, and that a microphone can only
// be in one room
//
// # Parameters
//
//   - t:
func TestRoomIndexes(t *testing.T) {
	db := mongotest.NewDB(t)
	room.ApplyIndexes(t.Context(), db)
	server, mic := uuid.New(), uuid.New()
	with := func(server, mic uuid.UUID) *room.Microphone {
		return &room.Microphone{ServerUUID: server, UUID: mic}
	}

	first := room.DBRoom{UUID: uuid.New(), Name: "Exam 1", Microphone: with(server, mic)}
	insert(t, db, room.Collection, "first", first, false)
	insert(t, db, room.Collection, "same name", room.DBRoom{UUID: uuid.New(), Name: "Exam 1"}, true)
	insert(t, db, room.Collection, "same microphone", room.DBRoom{UUID: uuid.New(), Name: "Exam 2", Microphone: with(server, mic)}, true)
	insert(t, db, room.Collection, "other microphone", room.DBRoom{UUID: uuid.New(), Name: "Exam 3", Microphone: with(server, uuid.New())}, false)
	insert(t, db, room.Collection, "same microphone UUID on another server", room.DBRoom{UUID: uuid.New(), Name: "Exam 4", Microphone: with(uuid.New(), mic)}, false)
	insert(t, db, room.Collection, "no microphone", room.DBRoom{UUID: uuid.New(), Name: "Lobby"}, false)
	insert(t, db, room.Collection, "also no microphone", room.DBRoom{UUID: uuid.New(), Name: "Office"}, false)

	var got room.DBRoom
	if err := db.Collection(room.Collection).FindOne(t.Context(), bson.M{"_id": first.UUID}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, first) {
		t.Errorf("got %+v, want %+v", got, first)
	}
}

// TestMicrophoneServerIndexes checks that names and URLs are unique, and
// that the microphones are saved
//
// # Parameters
//
//   - t:
func TestMicrophoneServerIndexes(t *testing.T) {
	db := mongotest.NewDB(t)
	microphone.ApplyIndexes(t.Context(), db)

	first := microphone.DBMicrophoneServer{
		UUID: uuid.New(), Name: "Front", URL: "http://10.0.0.1:50051",
		Microphones: []microphone.Microphone{
			{UUID: uuid.New(), Port: "pci-0000:00:14.0-usb-0:1:1.0", Name: "Blue Yeti"},
			{UUID: uuid.New(), Port: "pci-0000:00:14.0-usb-0:2:1.0", Name: "Blue Yeti"},
		},
	}
	insert(t, db, microphone.Collection, "first", first, false)
	insert(t, db, microphone.Collection, "same name", microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: "http://10.0.0.2:50051"}, true)
	insert(t, db, microphone.Collection, "same URL", microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Back", URL: "http://10.0.0.1:50051"}, true)
	insert(t, db, microphone.Collection, "other port on the same host", microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Middle", URL: "http://10.0.0.1:50052"}, false)
	insert(t, db, microphone.Collection, "other", microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Back", URL: "http://10.0.0.2:50051"}, false)

	var got microphone.DBMicrophoneServer
	if err := db.Collection(microphone.Collection).FindOne(t.Context(), bson.M{"_id": first.UUID}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, first) {
		t.Errorf("got %+v, want %+v", got, first)
	}
}
