package repository

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// newUser is a valid user with this username and state
//
// # Parameters
//
//   - username:
//   - state:
//
// # Returns
//
//   - user.DBUser:
func newUser(username string, state genuser.State) user.DBUser {
	return user.DBUser{
		UUID:           uuid.New(),
		Username:       username,
		FirstName:      "Test",
		LastName:       "User",
		HashedPassword: "not a real hash",
		Searchable:     "test user " + username,
		State:          state,
	}
}

// register saves the user and fails the test if there was a problem
//
// # Parameters
//
//   - t:
//   - db:
//   - dbUser:
func register(t *testing.T, db *mongo.Database, dbUser user.DBUser) {
	t.Helper()
	if problems := RegisterUser(t.Context(), db, dbUser); problems != nil {
		t.Fatalf("unable to register %s: %v", dbUser.Username, problems)
	}
}

// checkUser fails the test unless want was found without problems. Compares the
// BSON because optional fields are pointers.
//
// # Parameters
//
//   - t:
//   - got:
//   - problem:
//   - want:
func checkUser(t *testing.T, got *user.DBUser, problem *genutil.Problem, want user.DBUser) {
	t.Helper()
	if problem != nil {
		t.Fatalf("unexpected problem: %v", problem)
	}
	if got == nil {
		t.Fatal("user not found")
	}
	gotJSON, err := bson.MarshalExtJSON(got, true, false)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := bson.MarshalExtJSON(want, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("got %s, want %s", gotJSON, wantJSON)
	}
}

// TestFindUser checks all the ways to look up a single user
//
// # Parameters
//
//   - t:
func TestFindUser(t *testing.T) {
	db := mongotest.NewDB(t)

	// One user with every optional field set, and one with none
	full := newUser("trinity", genuser.State_ACTIVE)
	full.Alias = new("trin")
	full.Privileges = new(genuser.Privileges_DOCTOR)
	full.UserCode = new(42)
	register(t, db, full)
	minimal := newUser("neo", genuser.State_PENDING_APPROVAL)
	register(t, db, minimal)

	for _, want := range []user.DBUser{full, minimal} {
		t.Run("uuid of "+want.Username, func(t *testing.T) {
			got, problem := FindUserByUUID(t.Context(), db, want.UUID)
			checkUser(t, got, problem, want)
		})
		t.Run("username "+want.Username, func(t *testing.T) {
			got, problem := FindByUsername(t.Context(), db, want.Username)
			checkUser(t, got, problem, want)
		})
	}
	t.Run("user code", func(t *testing.T) {
		got, problem := FindByUserCode(t.Context(), db, 42)
		checkUser(t, got, problem, full)
	})

	// Not finding a user isn't a problem
	t.Run("missing", func(t *testing.T) {
		if got, problem := FindUserByUUID(t.Context(), db, uuid.New()); got != nil || problem != nil {
			t.Errorf("uuid: got %v, %v", got, problem)
		}
		if got, problem := FindByUsername(t.Context(), db, "smith"); got != nil || problem != nil {
			t.Errorf("username: got %v, %v", got, problem)
		}
		if got, problem := FindByUserCode(t.Context(), db, 7); got != nil || problem != nil {
			t.Errorf("user code: got %v, %v", got, problem)
		}
	})
}

// TestRegisterUserDuplicates checks that the problem names the field that is
// already taken, and that the user isn't saved
//
// # Parameters
//
//   - t:
func TestRegisterUserDuplicates(t *testing.T) {
	db := mongotest.NewDB(t)
	existing := newUser("neo", genuser.State_ACTIVE)
	existing.UserCode = new(1)
	register(t, db, existing)

	sameUsername := newUser("neo", genuser.State_ACTIVE)
	sameCode := newUser("trinity", genuser.State_ACTIVE)
	sameCode.UserCode = new(1)
	sameUUID := newUser("morpheus", genuser.State_ACTIVE)
	sameUUID.UUID = existing.UUID

	for _, test := range []struct {
		name        string
		dbUser      user.DBUser
		problemType genutil.ProblemType
		field       genutil.Field
	}{
		{"username", sameUsername, genutil.ProblemType_UNAVAILABLE, genutil.Field_USERNAME},
		{"user code", sameCode, genutil.ProblemType_UNAVAILABLE, genutil.Field_USER_CODE},
		// The client doesn't choose the uuid, so this one is our fault
		{"uuid", sameUUID, genutil.ProblemType_SERVER_ERROR, genutil.Field_NO_FIELD},
	} {
		t.Run(test.name, func(t *testing.T) {
			problems := RegisterUser(t.Context(), db, test.dbUser).GetProblems()
			if len(problems) != 1 {
				t.Fatalf("got %d problems, want 1: %v", len(problems), problems)
			}
			if got := problems[0]; got.GetProblemType() != test.problemType || got.GetField() != test.field {
				t.Errorf("got %v, want %v on field %s", got, test.problemType, test.field)
			}
		})
	}

	count, err := db.Collection(user.Collection).CountDocuments(t.Context(), bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("%d users saved, want 1", count)
	}
}

// TestGetAllUsersInState
//
// # Parameters
//
//   - t:
func TestGetAllUsersInState(t *testing.T) {
	db := mongotest.NewDB(t)
	register(t, db, newUser("neo", genuser.State_ACTIVE))
	register(t, db, newUser("trinity", genuser.State_ACTIVE))
	register(t, db, newUser("cypher", genuser.State_DELETED))

	for _, test := range []struct {
		name   string
		states []genuser.State
		want   []string
	}{
		{"one state", []genuser.State{genuser.State_ACTIVE}, []string{"neo", "trinity"}},
		{"two states", []genuser.State{genuser.State_ACTIVE, genuser.State_DELETED}, []string{"cypher", "neo", "trinity"}},
		{"no matches", []genuser.State{genuser.State_PENDING_APPROVAL}, nil},
		{"no states", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			users, problem := GetAllUsersInState(t.Context(), db, test.states)
			if problem != nil {
				t.Fatalf("unexpected problem: %v", problem)
			}
			var got []string
			for _, found := range users {
				got = append(got, found.Username)
			}
			// The order isn't guaranteed
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

// TestSearchUsers checks which users match, and the order they are returned in
//
// # Parameters
//
//   - t:
func TestSearchUsers(t *testing.T) {
	db := mongotest.NewDB(t)

	// The usernames are in the opposite order of the first names. The two
	// Jonathans only differ by UUID.
	low := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	high := uuid.MustParse("ffffffff-ffff-4fff-bfff-ffffffffffff")
	for _, u := range []struct {
		username  string
		firstName string
		uuid      uuid.UUID
		state     genuser.State
	}{
		{"a.deleted", "Aaron", uuid.New(), genuser.State_DELETED},
		{"b.pending", "Beth", uuid.New(), genuser.State_PENDING_APPROVAL},
		{"jonathan2", "Jonathan", high, genuser.State_ACTIVE},
		{"jonathan1", "Jonathan", low, genuser.State_ACTIVE},
		{"y", "bob", uuid.New(), genuser.State_ACTIVE},
		{"z", "Alice", uuid.New(), genuser.State_ACTIVE},
		{"x", "Carl", uuid.New(), genuser.State_ACTIVE},
	} {
		dbUser := newUser(u.username, u.state)
		dbUser.UUID = u.uuid
		dbUser.FirstName = u.firstName
		dbUser.LastName = "Smith"
		dbUser.UpdateSearchable()
		register(t, db, dbUser)
	}

	active := []genuser.State{genuser.State_ACTIVE}
	all := []genuser.State{genuser.State_PENDING_APPROVAL, genuser.State_ACTIVE, genuser.State_DELETED}
	for _, test := range []struct {
		name   string
		search string
		limit  int64
		states []genuser.State
		want   []string
	}{
		{"sorted by state, first name, uuid", "", 10, all, []string{"b.pending", "z", "y", "x", "jonathan1", "jonathan2", "a.deleted"}},
		{"states in another order", "", 10, []genuser.State{genuser.State_DELETED, genuser.State_ACTIVE}, []string{"a.deleted", "z", "y", "x", "jonathan1", "jonathan2"}},
		{"limit is after sorting", "", 2, all, []string{"b.pending", "z"}},
		{"middle of a word", "than", 10, all, []string{"jonathan1", "jonathan2"}},
		{"any case", " JONATHAN1 ", 10, all, []string{"jonathan1"}},
		{"words in any order", "smith bo", 10, all, []string{"y"}},
		{"every word has to match", "bob carl", 10, all, nil},
		{"only the requested states", "aaron", 10, active, nil},
		{"not a regex", ".", 10, all, []string{"b.pending", "a.deleted"}},
		{"invalid regex", "(", 10, all, nil},
		{"other fields aren't searched", "real", 10, all, nil},
		{"no states", "", 10, nil, nil},
		{"no limit", "", 0, all, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			users, problem := SearchUsers(t.Context(), db, test.search, test.limit, test.states)
			if problem != nil {
				t.Fatalf("unexpected problem: %v", problem)
			}
			var got []string
			for _, found := range users {
				got = append(got, found.Username)
				if found.HashedPassword != "" {
					t.Errorf("%s has a password hash", found.Username)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

// TestSessions checks that sessions are added, that only expired ones are
// cleared, and that users can't go over the session limit
//
// # Parameters
//
//   - t:
func TestSessions(t *testing.T) {
	db := mongotest.NewDB(t)
	maxSessions := config.GetServerConfig().MaxSessions

	newSession := func(device string, expiresIn time.Duration) user.Session {
		return user.Session{
			UUID:               uuid.New(),
			HashedSessionToken: "not a real hash",
			Expiration:         time.Now().Add(expiresIn).Unix(),
			DeviceName:         device,
		}
	}
	addUser := func(username string, state genuser.State, sessions []user.Session) uuid.UUID {
		dbUser := newUser(username, state)
		dbUser.Sessions = sessions
		register(t, db, dbUser)
		return dbUser.UUID
	}
	devices := func(userUUID uuid.UUID) []string {
		found, problem := FindUserByUUID(t.Context(), db, userUUID)
		if problem != nil || found == nil {
			t.Fatalf("unable to find user: %v", problem)
		}
		var names []string
		for _, session := range found.Sessions {
			names = append(names, session.DeviceName)
		}
		return names
	}

	t.Run("first session", func(t *testing.T) {
		userUUID := addUser("first", genuser.State_ACTIVE, []user.Session{})
		if problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("new", time.Hour)); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if got := devices(userUUID); !slices.Equal(got, []string{"new"}) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("clear expired sessions", func(t *testing.T) {
		sessions := []user.Session{newSession("active", time.Hour)}
		for range maxSessions {
			sessions = append(sessions, newSession("expired", -time.Hour))
		}
		userUUID := addUser("expired", genuser.State_ACTIVE, sessions)
		otherUUID := addUser("other", genuser.State_ACTIVE, []user.Session{newSession("expired", -time.Hour)})

		if problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("new", time.Hour)); problem == nil {
			t.Error("session was added before clearing the expired ones")
		}
		if problem := ClearExpiredSessionsByUuid(t.Context(), db, userUUID); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("new", time.Hour)); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if got := devices(userUUID); !slices.Equal(got, []string{"active", "new"}) {
			t.Errorf("got %v", got)
		}
		if got := devices(otherUUID); !slices.Equal(got, []string{"expired"}) {
			t.Errorf("another user was changed: %v", got)
		}

		if problem := ClearExpiredSessionsByUsername(t.Context(), db, "other"); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if got := devices(otherUUID); len(got) != 0 {
			t.Errorf("not cleared by username: %v", got)
		}
	})

	t.Run("nothing to clear", func(t *testing.T) {
		// Sessions is stored as null
		userUUID := addUser("null", genuser.State_ACTIVE, nil)
		if problem := ClearExpiredSessionsByUuid(t.Context(), db, userUUID); problem != nil {
			t.Errorf("null sessions: %v", problem)
		}
		if problem := ClearExpiredSessionsByUuid(t.Context(), db, uuid.New()); problem != nil {
			t.Errorf("missing user: %v", problem)
		}
	})

	t.Run("limit when logging in at once", func(t *testing.T) {
		userUUID := addUser("limit", genuser.State_ACTIVE, []user.Session{})
		var refused atomic.Int64
		var wg sync.WaitGroup
		for range maxSessions + 10 {
			wg.Go(func() {
				problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("device", time.Hour))
				if problem.GetProblemType() == genutil.ProblemType_UNAVAILABLE {
					refused.Add(1)
				} else if problem != nil {
					t.Errorf("unexpected problem: %v", problem)
				}
			})
		}
		wg.Wait()
		if got := len(devices(userUUID)); got != maxSessions || refused.Load() != 10 {
			t.Errorf("%d sessions and %d refused, want %d and 10", got, refused.Load(), maxSessions)
		}
	})

	t.Run("user isn't active", func(t *testing.T) {
		for _, state := range []genuser.State{genuser.State_PENDING_APPROVAL, genuser.State_DISABLED, genuser.State_DELETED} {
			userUUID := addUser(state.String(), state, []user.Session{})
			if problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("new", time.Hour)); problem == nil {
				t.Errorf("%s: session was added", state)
			}
			if got := devices(userUUID); len(got) != 0 {
				t.Errorf("%s: got %v", state, got)
			}
		}
	})

	t.Run("password changed while logging in", func(t *testing.T) {
		userUUID := addUser("changed", genuser.State_ACTIVE, []user.Session{newSession("old", time.Hour)})
		if problem := ChangeUserPassword(t.Context(), db, userUUID, "new hash"); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if problem := AddSession(t.Context(), db, userUUID, "not a real hash", newSession("new", time.Hour)); problem == nil {
			t.Error("session was added")
		}
		if got := devices(userUUID); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("remove sessions", func(t *testing.T) {
		makeSessions := func(username string) []user.Session {
			var sessions []user.Session
			for _, device := range []string{"a", "b", "c", "d"} {
				session := newSession(device, time.Hour)
				session.HashedSessionToken = username + " " + device
				sessions = append(sessions, session)
			}
			return sessions
		}
		sessions, otherSessions := makeSessions("leaving"), makeSessions("staying")
		userUUID := addUser("leaving", genuser.State_ACTIVE, sessions)
		otherUUID := addUser("staying", genuser.State_ACTIVE, otherSessions)

		check := func(name string, removed bool, problem *genutil.Problem, wantRemoved bool, want ...string) {
			t.Helper()
			if problem != nil || removed != wantRemoved {
				t.Errorf("%s: got %v, %v, want %v", name, removed, problem, wantRemoved)
			}
			if got := devices(userUUID); !slices.Equal(got, want) {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}
		removed, problem := RemoveSessionByHashedToken(t.Context(), db, userUUID, "leaving a")
		check("by token", removed, problem, true, "b", "c", "d")
		removed, problem = RemoveSessionByUUID(t.Context(), db, userUUID, sessions[2].UUID)
		check("by uuid", removed, problem, true, "b", "d")
		removed, problem = RemoveSessionByUUID(t.Context(), db, userUUID, sessions[2].UUID)
		check("already removed", removed, problem, false, "b", "d")
		removed, problem = RemoveSessionByHashedToken(t.Context(), db, userUUID, "staying a")
		check("token of another user", removed, problem, false, "b", "d")
		removed, problem = RemoveSessionByUUID(t.Context(), db, userUUID, otherSessions[0].UUID)
		check("uuid of another user", removed, problem, false, "b", "d")
		check("all", false, RemoveAllSessions(t.Context(), db, userUUID), false)

		if got := devices(otherUUID); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
			t.Errorf("another user was changed: %v", got)
		}
	})
}

// TestFindUserByHashedSessionToken checks that only valid sessions of active
// users are found
//
// # Parameters
//
//   - t:
func TestFindUserByHashedSessionToken(t *testing.T) {
	db := mongotest.NewDB(t)
	// Tokens start with the username they belong to
	addUser := func(username string, state genuser.State) {
		dbUser := newUser(username, state)
		dbUser.Sessions = []user.Session{
			{UUID: uuid.New(), HashedSessionToken: username + " expired", Expiration: time.Now().Add(-time.Hour).Unix()},
			{UUID: uuid.New(), HashedSessionToken: username + " valid", Expiration: time.Now().Add(time.Hour).Unix()},
		}
		register(t, db, dbUser)
	}
	addUser("neo", genuser.State_ACTIVE)
	addUser("trinity", genuser.State_ACTIVE)
	addUser("mouse", genuser.State_PENDING_APPROVAL)
	addUser("cypher", genuser.State_DELETED)

	for token, want := range map[string]string{
		"neo valid":     "neo",
		"trinity valid": "trinity",
		"neo expired":   "", // even though neo has another session that is valid
		"mouse valid":   "",
		"cypher valid":  "",
		"unknown":       "",
		"":              "",
	} {
		t.Run(token, func(t *testing.T) {
			found, problem := FindUserByHashedSessionToken(t.Context(), db, token)
			if problem != nil {
				t.Fatalf("unexpected problem: %v", problem)
			}
			got := ""
			if found != nil {
				got = found.Username
			}
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// TestUpdateUserDetails checks that only the given fields are changed, and that
// the searchable field is always up to date
//
// # Parameters
//
//   - t:
func TestUpdateUserDetails(t *testing.T) {
	db := mongotest.NewDB(t)
	userCode := 0
	addUser := func(username string) user.DBUser {
		userCode++
		dbUser := newUser(username, genuser.State_ACTIVE)
		dbUser.Alias = new("Al")
		dbUser.UserCode = new(userCode)
		dbUser.Privileges = new(genuser.Privileges_DOCTOR)
		dbUser.Sessions = []user.Session{{UUID: uuid.New(), HashedSessionToken: username, Expiration: 1}}
		dbUser.UpdateSearchable()
		register(t, db, dbUser)
		return dbUser
	}

	for _, test := range []struct {
		name   string
		update user.DetailsUpdate
		change func(*user.DBUser)
	}{
		{"nothing", user.DetailsUpdate{}, func(u *user.DBUser) {}},
		{"one field", user.DetailsUpdate{FirstName: new("Élodie")}, func(u *user.DBUser) { u.FirstName = "Élodie" }},
		{"remove alias", user.DetailsUpdate{Alias: new("")}, func(u *user.DBUser) { u.Alias = nil }},
		{"every field", user.DetailsUpdate{FirstName: new("A"), LastName: new("B"), Alias: new("C")}, func(u *user.DBUser) {
			u.FirstName, u.LastName, u.Alias = "A", "B", new("C")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := addUser(strings.ReplaceAll(test.name, " ", ""))
			got, problem := UpdateUserDetails(t.Context(), db, want.UUID, test.update)
			test.change(&want)
			want.UpdateSearchable()
			checkUser(t, got, problem, want)
			saved, problem := FindUserByUUID(t.Context(), db, want.UUID)
			checkUser(t, saved, problem, want)
		})
	}

	t.Run("missing user", func(t *testing.T) {
		if _, problem := UpdateUserDetails(t.Context(), db, uuid.New(), user.DetailsUpdate{LastName: new("A")}); problem.GetProblemType() != genutil.ProblemType_NOT_FOUND {
			t.Errorf("got %v", problem)
		}
	})

	t.Run("at once", func(t *testing.T) {
		want := addUser("concurrent")
		var wg sync.WaitGroup
		for _, update := range []user.DetailsUpdate{{FirstName: new("X")}, {LastName: new("Y")}, {Alias: new("Z")}} {
			wg.Go(func() {
				if _, problem := UpdateUserDetails(t.Context(), db, want.UUID, update); problem != nil {
					t.Errorf("unexpected problem: %v", problem)
				}
			})
		}
		wg.Wait()
		want.FirstName, want.LastName, want.Alias = "X", "Y", new("Z")
		want.UpdateSearchable()
		saved, problem := FindUserByUUID(t.Context(), db, want.UUID)
		checkUser(t, saved, problem, want)
	})
}

// TestAdminUpdates checks changing the state, privileges and password of a user
//
// # Parameters
//
//   - t:
func TestAdminUpdates(t *testing.T) {
	db := mongotest.NewDB(t)
	addUser := func(username string, privileges *genuser.Privileges) user.DBUser {
		dbUser := newUser(username, genuser.State_ACTIVE)
		dbUser.Privileges = privileges
		dbUser.Sessions = []user.Session{{UUID: uuid.New(), HashedSessionToken: username, Expiration: 1}}
		register(t, db, dbUser)
		return dbUser
	}
	checkSaved := func(t *testing.T, want user.DBUser) {
		t.Helper()
		saved, problem := FindUserByUUID(t.Context(), db, want.UUID)
		checkUser(t, saved, problem, want)
	}

	t.Run("state", func(t *testing.T) {
		states := []genuser.State{genuser.State_PENDING_APPROVAL, genuser.State_DISABLED, genuser.State_DELETED, genuser.State_ACTIVE}
		want := addUser("neo", nil)
		for _, state := range states {
			got, problem := UpdateUserState(t.Context(), db, want.UUID, want.State, state)
			want.State, want.Sessions = state, []user.Session{}
			checkUser(t, got, problem, want)
			checkSaved(t, want)
		}

		// Someone else changed the state first
		other := addUser("trinity", nil)
		if _, problem := UpdateUserState(t.Context(), db, other.UUID, genuser.State_PENDING_APPROVAL, genuser.State_DISABLED); problem.GetProblemType() != genutil.ProblemType_UNAVAILABLE {
			t.Errorf("unexpected state: got %v", problem)
		}
		checkSaved(t, other)
	})

	t.Run("state of an admin", func(t *testing.T) {
		admin := addUser("morpheus", new(genuser.Privileges_ADMIN))
		for _, state := range []genuser.State{genuser.State_PENDING_APPROVAL, genuser.State_DELETED} {
			if _, problem := UpdateUserState(t.Context(), db, admin.UUID, admin.State, state); problem.GetProblemType() != genutil.ProblemType_UNAVAILABLE {
				t.Errorf("%s: got %v", state, problem)
			}
			checkSaved(t, admin)
		}
		for _, state := range []genuser.State{genuser.State_DISABLED, genuser.State_ACTIVE} {
			got, problem := UpdateUserState(t.Context(), db, admin.UUID, admin.State, state)
			admin.State, admin.Sessions = state, []user.Session{}
			checkUser(t, got, problem, admin)
		}
	})

	t.Run("privileges", func(t *testing.T) {
		want := addUser("tank", nil)
		for _, privileges := range []genuser.Privileges{genuser.Privileges_DOCTOR, genuser.Privileges_NONE, genuser.Privileges_ADMIN, genuser.Privileges_ADMIN} {
			got, problem := UpdateUserPrivileges(t.Context(), db, want.UUID, privileges)
			want.Privileges = new(privileges)
			checkUser(t, got, problem, want)
			checkSaved(t, want)
		}
		// Now they are an admin
		for _, privileges := range []genuser.Privileges{genuser.Privileges_NONE, genuser.Privileges_GUEST, genuser.Privileges_STAFF, genuser.Privileges_DOCTOR} {
			if _, problem := UpdateUserPrivileges(t.Context(), db, want.UUID, privileges); problem.GetProblemType() != genutil.ProblemType_UNAVAILABLE {
				t.Errorf("%s: got %v", privileges, problem)
			}
			checkSaved(t, want)
		}
	})

	t.Run("password", func(t *testing.T) {
		for _, want := range []user.DBUser{addUser("noprivileges", nil), addUser("doctor", new(genuser.Privileges_DOCTOR))} {
			if _, problem := AddPasswordAttempt(t.Context(), db, want.UUID); problem != nil {
				t.Errorf("%s: unexpected problem: %v", want.Username, problem)
			}
			if problem := ChangeUserPassword(t.Context(), db, want.UUID, "new hash"); problem != nil {
				t.Errorf("%s: unexpected problem: %v", want.Username, problem)
			}
			want.HashedPassword, want.Sessions, want.PasswordAttempts = "new hash", []user.Session{}, 0
			checkSaved(t, want)
		}

		admin := addUser("admin", new(genuser.Privileges_ADMIN))
		if problem := ChangeUserPassword(t.Context(), db, admin.UUID, "new hash"); problem.GetProblemType() != genutil.ProblemType_UNAVAILABLE || problem.GetField() != genutil.Field_PASSWORD {
			t.Errorf("admin: got %v", problem)
		}
		checkSaved(t, admin)
	})

	t.Run("missing user", func(t *testing.T) {
		_, state := UpdateUserState(t.Context(), db, uuid.New(), genuser.State_DISABLED, genuser.State_ACTIVE)
		_, privileges := UpdateUserPrivileges(t.Context(), db, uuid.New(), genuser.Privileges_STAFF)
		password := ChangeUserPassword(t.Context(), db, uuid.New(), "new hash")
		attempts := ResetPasswordAttempts(t.Context(), db, uuid.New())
		for _, problem := range []*genutil.Problem{state, privileges, password, attempts} {
			if problem.GetProblemType() != genutil.ProblemType_NOT_FOUND {
				t.Errorf("got %v", problem)
			}
		}
	})
}

// TestWatchUser checks that every change to the user is seen, and nothing else
//
// # Parameters
//
//   - t:
func TestWatchUser(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	want, other := newUser("neo", genuser.State_ACTIVE), newUser("trinity", genuser.State_ACTIVE)
	register(t, db, want)
	register(t, db, other)

	// Every step makes the change that the next one should see
	step := 0
	for got, problem := range WatchUser(ctx, db, want.UUID) {
		step++
		if step < 4 {
			checkUser(t, got, problem, want)
		}
		switch step {
		case 1:
			if _, problem := UpdateUserPrivileges(ctx, db, other.UUID, genuser.Privileges_STAFF); problem != nil {
				t.Fatal(problem)
			}
			want.Privileges = new(genuser.Privileges_DOCTOR)
			if _, problem := UpdateUserPrivileges(ctx, db, want.UUID, genuser.Privileges_DOCTOR); problem != nil {
				t.Fatal(problem)
			}
		case 2:
			session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: 1}
			want.Sessions = []user.Session{session}
			if _, err := db.Collection(user.Collection).UpdateOne(ctx, bson.M{"_id": want.UUID}, bson.M{"$set": bson.M{"sessions": want.Sessions}}); err != nil {
				t.Fatal(err)
			}
		case 3:
			if _, err := db.Collection(user.Collection).DeleteOne(ctx, bson.M{"_id": want.UUID}); err != nil {
				t.Fatal(err)
			}
		case 4:
			if got != nil || problem != nil {
				t.Errorf("deleted user: got %v, %v", got, problem)
			}
			// Stops without a problem
			cancel()
		default:
			t.Fatalf("got %v, %v after canceling", got, problem)
		}
	}
	if step != 4 {
		t.Errorf("stopped after %d steps, want 4", step)
	}
}

// TestWatchUserOthers checks watching a user together with all users and another
// collection. A change to someone else isn't a change to the user, and dropping a
// collection isn't about any document.
//
// # Parameters
//
//   - t:
func TestWatchUserOthers(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	want, other := newUser("neo", genuser.State_ACTIVE), newUser("trinity", genuser.State_ACTIVE)
	register(t, db, want)
	register(t, db, other)
	if _, err := db.Collection("others").InsertOne(ctx, bson.M{"_id": 1}); err != nil {
		t.Fatal(err)
	}

	step := 0
	for got, problem := range WatchUser(ctx, db, want.UUID, user.Collection, "others") {
		step++
		if step > 3 {
			break
		}
		checkUser(t, got, problem, want)
		switch step {
		case 1:
			if _, problem := UpdateUserPrivileges(ctx, db, other.UUID, genuser.Privileges_STAFF); problem != nil {
				t.Fatal(problem)
			}
		case 2:
			if err := db.Collection("others").Drop(ctx); err != nil {
				t.Fatal(err)
			}
		case 3:
			cancel()
		}
	}
	if step != 3 {
		t.Errorf("stopped after %d steps, want 3", step)
	}
}

// TestDatabaseErrors checks that every function returns a SERVER_ERROR when the
// database fails, using a canceled context to make it fail
//
// # Parameters
//
//   - t:
func TestDatabaseErrors(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, byUUID := FindUserByUUID(ctx, db, uuid.New())
	_, byUsername := FindByUsername(ctx, db, "neo")
	_, byUserCode := FindByUserCode(ctx, db, 1)
	_, inState := GetAllUsersInState(ctx, db, []genuser.State{genuser.State_ACTIVE})
	_, search := SearchUsers(ctx, db, "neo", 1, []genuser.State{genuser.State_ACTIVE})
	session := AddSession(ctx, db, uuid.New(), "", user.Session{})
	_, attempt := AddPasswordAttempt(ctx, db, uuid.New())
	clearedByUUID := ClearExpiredSessionsByUuid(ctx, db, uuid.New())
	clearedByUsername := ClearExpiredSessionsByUsername(ctx, db, "neo")
	_, bySession := FindUserByHashedSessionToken(ctx, db, "token")
	_, updated := UpdateUserDetails(ctx, db, uuid.New(), user.DetailsUpdate{FirstName: new("A")})
	_, updatedState := UpdateUserState(ctx, db, uuid.New(), genuser.State_DISABLED, genuser.State_ACTIVE)
	_, updatedPrivileges := UpdateUserPrivileges(ctx, db, uuid.New(), genuser.Privileges_STAFF)
	_, removedByToken := RemoveSessionByHashedToken(ctx, db, uuid.New(), "token")
	_, removedByUUID := RemoveSessionByUUID(ctx, db, uuid.New(), uuid.New())
	_, byAPIKey := FindUserByAPIKey(ctx, db, uuid.New())
	_, withAPIKeys := GetUsersWithAPIKeys(ctx, db)
	_, apiKeyState := SetAPIKeyState(ctx, db, nil, uuid.New(), apiKeyPaused)
	_, deletedAPIKey := DeleteAPIKey(ctx, db, nil, uuid.New())
	problems := map[string]*genutil.Problem{
		"AddAPIKey":                      AddAPIKey(ctx, db, uuid.New(), newAPIKey("Button")),
		"FindUserByAPIKey":               byAPIKey,
		"GetUsersWithAPIKeys":            withAPIKeys,
		"SetAPIKeyState":                 apiKeyState,
		"PauseAllAPIKeys":                PauseAllAPIKeys(ctx, db, nil),
		"DeleteAPIKey":                   deletedAPIKey,
		"DeleteAllAPIKeys":               DeleteAllAPIKeys(ctx, db, nil),
		"FindUserByUUID":                 byUUID,
		"FindByUsername":                 byUsername,
		"FindByUserCode":                 byUserCode,
		"GetAllUsersInState":             inState,
		"SearchUsers":                    search,
		"AddSession":                     session,
		"ClearExpiredSessionsByUuid":     clearedByUUID,
		"ClearExpiredSessionsByUsername": clearedByUsername,
		"FindUserByHashedSessionToken":   bySession,
		"UpdateUserDetails":              updated,
		"UpdateUserState":                updatedState,
		"UpdateUserPrivileges":           updatedPrivileges,
		"ChangeUserPassword":             ChangeUserPassword(ctx, db, uuid.New(), "new hash"),
		"AddPasswordAttempt":             attempt,
		"ResetPasswordAttempts":          ResetPasswordAttempts(ctx, db, uuid.New()),
		"RemoveSessionByHashedToken":     removedByToken,
		"RemoveSessionByUUID":            removedByUUID,
		"RemoveAllSessions":              RemoveAllSessions(ctx, db, uuid.New()),
	}
	if registered := RegisterUser(ctx, db, newUser("neo", genuser.State_ACTIVE)).GetProblems(); len(registered) == 1 {
		problems["RegisterUser"] = registered[0]
	} else {
		t.Errorf("RegisterUser: got %v, want 1 problem", registered)
	}

	for name, problem := range problems {
		if problem == nil || problem.GetProblemType() != genutil.ProblemType_SERVER_ERROR {
			t.Errorf("%s: got %v, want a SERVER_ERROR", name, problem)
		}
	}
}
