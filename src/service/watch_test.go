package service

import (
	"slices"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
)

// withToken is what requests are made with in most tests, by a user who is logged in with
// the session token "token"
var withToken = user.Credential{HashedSessionToken: "token"}

// TestMakeSessionsResponse checks the order of the sessions, and that expired ones
// are left out
//
// # Parameters
//
//   - t:
func TestMakeSessionsResponse(t *testing.T) {
	now := time.Now().Unix()
	session := func(name, id string, expiresIn int64) user.Session {
		return user.Session{DeviceName: name, UUID: uuid.MustParse(id + "0000000-0000-0000-0000-000000000000"), Expiration: now + expiresIn}
	}
	response := makeSessionsResponse([]user.Session{
		session("last", "1", 300),
		session("tie b", "b", 200),
		session("expired", "0", -1),
		session("tie a", "a", 200),
		session("tie 9", "9", 200),
		session("first", "f", 100),
	})

	var got []string
	for _, session := range response.Sessions {
		got = append(got, session.Device)
	}
	if want := []string{"first", "tie 9", "tie a", "tie b", "last"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
