package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// addSessionOwner saves an active user with a session on each of these devices. The hash of
// the session token is the name of the device, and the first one expires first.
func addSessionOwner(t *testing.T, db *mongo.Database, username string, privileges genuser.Privileges, devices ...string) *user.DBUser {
	t.Helper()
	owner := user.DBUser{UUID: uuid.New(), Username: username, FirstName: "First " + username, LastName: "Last", State: genuser.State_ACTIVE, Privileges: &privileges, Sessions: []user.Session{}}
	for i, device := range devices {
		owner.Sessions = append(owner.Sessions, user.Session{UUID: uuid.New(), HashedSessionToken: device, DeviceName: device, Expiration: time.Now().Unix() + 60 + int64(i)})
	}
	if problems := repository.RegisterUser(t.Context(), db, owner); problems != nil {
		t.Fatal(problems)
	}
	return &owner
}

// TestWatchAllSessions checks that admins see the sessions of everyone grouped by user, also
// when they change or expire, and only for as long as they are an admin
//
// # Parameters
//
//   - t:
func TestWatchAllSessions(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// Not in the order of their usernames
	trinity := addSessionOwner(t, db, "trinity", genuser.Privileges_NONE, "phone", "tablet")
	admin := addSessionOwner(t, db, "admin", genuser.Privileges_ADMIN, "desk", "laptop")
	neo := addSessionOwner(t, db, "neo", genuser.Privileges_NONE)

	type watcher struct {
		responses chan []string
		ended     chan error
	}
	watch := func(dbUser *user.DBUser, credential user.Credential) watcher {
		w := watcher{make(chan []string, 20), make(chan error, 1)}
		go func() {
			w.ended <- SvcWatchAllSessions(ctx, db, dbUser, credential, func(response *genauth.WatchAllSessionsResponse) error {
				var got []string
				for _, owner := range response.Users {
					if owner.FirstName != "First "+owner.Username || owner.LastName != "Last" {
						t.Errorf("wrong name: %v", owner)
					}
					got = append(got, "@"+owner.Username)
					for _, session := range owner.Sessions {
						if session.IsThisSession {
							session.Device += " (this one)"
						}
						got = append(got, session.Device)
					}
				}
				w.responses <- got
				return nil
			})
		}()
		return w
	}
	next := func(name string, w watcher, want ...string) {
		t.Helper()
		select {
		case got := <-w.responses:
			if !slices.Equal(got, want) {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		case err := <-w.ended:
			t.Fatalf("%s: ended with %v", name, err)
		}
	}

	all := watch(admin, user.Credential{HashedSessionToken: "laptop"})
	next("at the start", all, "@admin", "desk", "laptop (this one)", "@trinity", "phone", "tablet")

	// Nobody has to be watching their own ones for that
	expiring := user.Session{UUID: uuid.New(), HashedSessionToken: "tv", DeviceName: "tv", Expiration: time.Now().Unix() + 2}
	if problem := repository.AddSession(ctx, db, neo.UUID, "", expiring); problem != nil {
		t.Fatal(problem)
	}
	next("logged in", all, "@admin", "desk", "laptop (this one)", "@neo", "tv", "@trinity", "phone", "tablet")
	next("expired", all, "@admin", "desk", "laptop (this one)", "@trinity", "phone", "tablet")

	if response := SvcLogoutSession(ctx, db, admin, &genauth.LogoutSessionRequest{UserUuid: trinity.UUID.String(), SessionUuid: trinity.Sessions[0].UUID.String()}); response.Problem != nil {
		t.Error(response.Problem)
	}
	next("one ended", all, "@admin", "desk", "laptop (this one)", "@trinity", "tablet")
	if response := SvcLogoutUser(ctx, db, admin, &genauth.LogoutUserRequest{UserUuid: trinity.UUID.String()}); response.Problem != nil {
		t.Error(response.Problem)
	}
	next("all ended", all, "@admin", "desk", "laptop (this one)")

	// With an API key, none of them is the one of the request
	key := createAPIKey(t, db, admin, "Key")
	// The one from before doesn't have the key
	found, problem := repository.FindUserByUUID(ctx, db, admin.UUID)
	if problem != nil {
		t.Fatal(problem)
	}
	withKey := watch(found, user.Credential{APIKeyUUID: uuid.MustParse(key.Details.Uuid)})
	next("with an API key", withKey, "@admin", "desk", "laptop")

	if response := SvcLogoutSession(ctx, db, admin, &genauth.LogoutSessionRequest{UserUuid: admin.UUID.String(), SessionUuid: admin.Sessions[1].UUID.String()}); response.Problem != nil {
		t.Error(response.Problem)
	}
	if err := <-all.ended; status.Code(err) != codes.Unauthenticated {
		t.Errorf("own session ended: got %v", err)
	}
	next("the other one goes on", withKey, "@admin", "desk")

	if _, err := db.Collection(user.Collection).UpdateByID(ctx, admin.UUID, bson.M{"$set": bson.M{"privileges": genuser.Privileges_DOCTOR}}); err != nil {
		t.Fatal(err)
	}
	if err := <-withKey.ended; status.Code(err) != codes.PermissionDenied {
		t.Errorf("not an admin anymore: got %v", err)
	}
}

// TestLogoutByAdmin checks the problems, and that only the right sessions are ended
//
// # Parameters
//
//   - t:
func TestLogoutByAdmin(t *testing.T) {
	db := mongotest.NewDB(t)
	admin := addSessionOwner(t, db, "admin", genuser.Privileges_ADMIN, "desk")
	neo := addSessionOwner(t, db, "neo", genuser.Privileges_NONE, "phone", "tablet")
	nobody := uuid.NewString()

	check := func(name string, problem *genutil.Problem, wantType genutil.ProblemType, wantField genutil.Field) {
		t.Helper()
		if problem == nil || problem.ProblemType != wantType || problem.GetField() != wantField {
			t.Errorf("%s: got %v", name, problem)
		}
	}
	for _, test := range []struct {
		name, user, session string
		wantType            genutil.ProblemType
		wantField           genutil.Field
	}{
		{"no user", "", neo.Sessions[0].UUID.String(), genutil.ProblemType_INVALID_INPUT, genutil.Field_USER_UUID},
		{"no session", neo.UUID.String(), "", genutil.ProblemType_INVALID_INPUT, genutil.Field_SESSION_UUID},
		{"unknown user", nobody, neo.Sessions[0].UUID.String(), genutil.ProblemType_NOT_FOUND, genutil.Field_SESSION_UUID},
		{"session of someone else", admin.UUID.String(), neo.Sessions[0].UUID.String(), genutil.ProblemType_NOT_FOUND, genutil.Field_SESSION_UUID},
	} {
		check(test.name, SvcLogoutSession(t.Context(), db, admin, &genauth.LogoutSessionRequest{UserUuid: test.user, SessionUuid: test.session}).Problem, test.wantType, test.wantField)
	}
	check("all of an invalid user", SvcLogoutUser(t.Context(), db, admin, &genauth.LogoutUserRequest{UserUuid: "neo"}).Problem, genutil.ProblemType_INVALID_INPUT, genutil.Field_USER_UUID)
	check("all of an unknown user", SvcLogoutUser(t.Context(), db, admin, &genauth.LogoutUserRequest{UserUuid: nobody}).Problem, genutil.ProblemType_NOT_FOUND, genutil.Field_USER_UUID)

	count := func(owner *user.DBUser) int {
		t.Helper()
		found, problem := repository.FindUserByUUID(t.Context(), db, owner.UUID)
		if problem != nil {
			t.Fatal(problem)
		}
		return len(found.Sessions)
	}
	if got := count(neo); got != 2 {
		t.Errorf("neo has %d sessions after requests that don't work", got)
	}
	// Twice, there are none left after the first time
	for range 2 {
		if problem := SvcLogoutUser(t.Context(), db, admin, &genauth.LogoutUserRequest{UserUuid: neo.UUID.String()}).Problem; problem != nil {
			t.Error(problem)
		}
	}
	if got := count(neo); got != 0 {
		t.Errorf("neo still has %d sessions", got)
	}
	if got := count(admin); got != 1 {
		t.Errorf("the admin has %d sessions", got)
	}
}
