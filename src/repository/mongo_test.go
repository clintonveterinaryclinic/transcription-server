package repository

import (
	"context"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// testDB connects to the MongoDB in the environment and returns a new, empty
// database with the user indexes. It is dropped when the test ends, so the
// database in MONGO_DB is never touched. Skips the test if the environment
// isn't set, see local-dev/env.
//
// # Parameters
//
//   - t:
//
// # Returns
//
//   - *mongo.Database:
func testDB(t *testing.T) *mongo.Database {
	t.Helper()
	if os.Getenv("MONGO_REPLICA_URIS") == "" {
		t.Skip("MONGO_REPLICA_URIS is not set, skipping tests that need MongoDB")
	}

	client := mongowrap.GetClient(config.GetServerConfig(), model.NewRegistry())
	db := client.Database("repository_test_" + uuid.NewString())
	t.Cleanup(func() {
		// t.Context() is already canceled during cleanup
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(ctx); err != nil {
			t.Errorf("unable to drop %s: %v", db.Name(), err)
		}
		if err := client.Disconnect(ctx); err != nil {
			t.Errorf("unable to disconnect: %v", err)
		}
	})
	user.ApplyIndexes(t.Context(), db)
	return db
}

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
	db := testDB(t)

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
	db := testDB(t)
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
		field       string
	}{
		{"username", sameUsername, genutil.ProblemType_UNAVAILABLE, "username"},
		{"user code", sameCode, genutil.ProblemType_UNAVAILABLE, "user_code"},
		// The client doesn't choose the uuid, so this one is our fault
		{"uuid", sameUUID, genutil.ProblemType_SERVER_ERROR, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			problems := RegisterUser(t.Context(), db, test.dbUser).GetProblems()
			if len(problems) != 1 {
				t.Fatalf("got %d problems, want 1: %v", len(problems), problems)
			}
			if got := problems[0]; got.GetProblemType() != test.problemType || got.GetField() != test.field {
				t.Errorf("got %v, want %v on field %q", got, test.problemType, test.field)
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
	db := testDB(t)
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
	db := testDB(t)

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
	db := testDB(t)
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
		if problem := AddSession(t.Context(), db, userUUID, newSession("new", time.Hour)); problem != nil {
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

		if problem := AddSession(t.Context(), db, userUUID, newSession("new", time.Hour)); problem == nil {
			t.Error("session was added before clearing the expired ones")
		}
		if problem := ClearExpiredSessionsByUuid(t.Context(), db, userUUID); problem != nil {
			t.Fatalf("unexpected problem: %v", problem)
		}
		if problem := AddSession(t.Context(), db, userUUID, newSession("new", time.Hour)); problem != nil {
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
				problem := AddSession(t.Context(), db, userUUID, newSession("device", time.Hour))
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
		userUUID := addUser("pending", genuser.State_PENDING_APPROVAL, []user.Session{})
		if problem := AddSession(t.Context(), db, userUUID, newSession("new", time.Hour)); problem == nil {
			t.Error("session was added")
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
	db := testDB(t)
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

// TestDatabaseErrors checks that every function returns a SERVER_ERROR when the
// database fails, using a canceled context to make it fail
//
// # Parameters
//
//   - t:
func TestDatabaseErrors(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, byUUID := FindUserByUUID(ctx, db, uuid.New())
	_, byUsername := FindByUsername(ctx, db, "neo")
	_, byUserCode := FindByUserCode(ctx, db, 1)
	_, inState := GetAllUsersInState(ctx, db, []genuser.State{genuser.State_ACTIVE})
	_, search := SearchUsers(ctx, db, "neo", 1, []genuser.State{genuser.State_ACTIVE})
	session := AddSession(ctx, db, uuid.New(), user.Session{})
	clearedByUUID := ClearExpiredSessionsByUuid(ctx, db, uuid.New())
	clearedByUsername := ClearExpiredSessionsByUsername(ctx, db, "neo")
	_, bySession := FindUserByHashedSessionToken(ctx, db, "token")
	problems := map[string]*genutil.Problem{
		"FindUserByUUID":                 byUUID,
		"FindByUsername":                 byUsername,
		"FindByUserCode":                 byUserCode,
		"GetAllUsersInState":             inState,
		"SearchUsers":                    search,
		"AddSession":                     session,
		"ClearExpiredSessionsByUuid":     clearedByUUID,
		"ClearExpiredSessionsByUsername": clearedByUsername,
		"FindUserByHashedSessionToken":   bySession,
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
