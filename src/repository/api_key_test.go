package repository

import (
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

	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

const (
	apiKeyActive = genapikey.ApiKeyState_ACTIVE
	apiKeyPaused = genapikey.ApiKeyState_PAUSED
)

// newAPIKey is an active API key that never expires, without a real hash
func newAPIKey(name string) user.APIKey {
	return user.APIKey{UUID: uuid.New(), Name: name, State: apiKeyActive, HashedSecret: "hash of " + name, Created: time.Now().Unix()}
}

// addAPIKeys gives a user API keys with these names
func addAPIKeys(t *testing.T, db *mongo.Database, owner uuid.UUID, names ...string) []user.APIKey {
	t.Helper()
	var added []user.APIKey
	for _, name := range names {
		key := newAPIKey(name)
		if problem := AddAPIKey(t.Context(), db, owner, key); problem != nil {
			t.Fatal(problem)
		}
		added = append(added, key)
	}
	return added
}

// checkAPIKeys fails the test unless a user has exactly these, like "Button PAUSED"
func checkAPIKeys(t *testing.T, db *mongo.Database, owner uuid.UUID, name string, want ...string) {
	t.Helper()
	found, problem := FindUserByUUID(t.Context(), db, owner)
	if problem != nil || found == nil {
		t.Fatalf("%s: unable to find the user: %v", name, problem)
	}
	var got []string
	for _, key := range found.APIKeys {
		got = append(got, key.Name+" "+key.State.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

// TestAddAPIKey checks the limit when many are made at once, and that it also works for
// users who are saved without the field
//
// # Parameters
//
//   - t:
func TestAddAPIKey(t *testing.T) {
	db, limit := mongotest.NewDB(t), config.GetServerConfig().MaxAPIKeys
	// More than one user without any, so the unique index can't count them as duplicates
	neo, trinity, disabled := newUser("neo", genuser.State_ACTIVE), newUser("trinity", genuser.State_ACTIVE), newUser("cypher", genuser.State_DISABLED)
	for _, dbUser := range []user.DBUser{neo, trinity, disabled} {
		register(t, db, dbUser)
		if count, err := db.Collection(user.Collection).CountDocuments(t.Context(), bson.M{"_id": dbUser.UUID, "api_keys": bson.M{"$exists": false}}); err != nil || count != 1 {
			t.Errorf("%s was saved with the field: %v", dbUser.Username, err)
		}
	}

	var added atomic.Int64
	var wg sync.WaitGroup
	for range limit * 4 {
		wg.Go(func() {
			switch problem := AddAPIKey(t.Context(), db, neo.UUID, newAPIKey("Button")); {
			case problem == nil:
				added.Add(1)
			case problem.GetProblemType() != genutil.ProblemType_UNAVAILABLE || problem.Field != nil:
				t.Errorf("got %v", problem)
			}
		})
	}
	wg.Wait()
	if got := added.Load(); got != int64(limit) {
		t.Errorf("%d were added, want %d", got, limit)
	}
	found, _ := FindUserByUUID(t.Context(), db, neo.UUID)
	if len(found.APIKeys) != limit {
		t.Fatalf("%d were saved, want %d", len(found.APIKeys), limit)
	}

	// Paused ones count too, deleted ones don't
	if problem := PauseAllAPIKeys(t.Context(), db, &neo.UUID); problem != nil {
		t.Error(problem)
	}
	if problem := AddAPIKey(t.Context(), db, neo.UUID, newAPIKey("Another")); problem == nil {
		t.Error("added one when the others are paused")
	}
	if _, problem := DeleteAPIKey(t.Context(), db, &neo.UUID, found.APIKeys[0].UUID); problem != nil {
		t.Error(problem)
	}
	addAPIKeys(t, db, neo.UUID, "Another")

	// The UUIDs are unique, also in the keys of someone else
	taken := newAPIKey("Taken")
	taken.UUID = found.APIKeys[1].UUID
	if problem := AddAPIKey(t.Context(), db, trinity.UUID, taken); problem.GetProblemType() != genutil.ProblemType_SERVER_ERROR {
		t.Errorf("a UUID that is taken: got %v", problem)
	}
	if problem := AddAPIKey(t.Context(), db, disabled.UUID, newAPIKey("Button")); problem == nil {
		t.Error("added one to a disabled user")
	}
}

// TestChangeAPIKeys checks pausing, resuming, and deleting, and whose API keys are changed
//
// # Parameters
//
//   - t:
func TestChangeAPIKeys(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	neo, trinity, nobody := newUser("neo", genuser.State_ACTIVE), newUser("trinity", genuser.State_ACTIVE), newUser("tank", genuser.State_ACTIVE)
	register(t, db, neo)
	register(t, db, trinity)
	register(t, db, nobody)
	neos, trinitys := addAPIKeys(t, db, neo.UUID, "A", "B", "C"), addAPIKeys(t, db, trinity.UUID, "D")

	// Twice is fine
	for range 2 {
		owner, problem := SetAPIKeyState(ctx, db, &neo.UUID, neos[1].UUID, apiKeyPaused)
		if problem != nil || owner.UUID != neo.UUID || owner.FindAPIKey(neos[1].UUID).State != apiKeyPaused {
			t.Errorf("pause: got %v, %v", owner, problem)
		}
	}
	checkAPIKeys(t, db, neo.UUID, "one paused", "A ACTIVE", "B PAUSED", "C ACTIVE")

	// Someone else's, and one that doesn't exist
	for _, id := range []uuid.UUID{trinitys[0].UUID, uuid.New()} {
		_, changed := SetAPIKeyState(ctx, db, &neo.UUID, id, apiKeyPaused)
		_, deleted := DeleteAPIKey(ctx, db, &neo.UUID, id)
		for _, problem := range []*genutil.Problem{changed, deleted} {
			if problem.GetProblemType() != genutil.ProblemType_NOT_FOUND || problem.GetField() != genutil.Field_API_KEY_UUID {
				t.Errorf("not theirs: got %v", problem)
			}
		}
	}
	checkAPIKeys(t, db, trinity.UUID, "not touched", "D ACTIVE")

	// Anyone's
	if owner, problem := SetAPIKeyState(ctx, db, nil, trinitys[0].UUID, apiKeyPaused); problem != nil || owner.Username != "trinity" {
		t.Errorf("pause anyone's: got %v, %v", owner, problem)
	}
	SetAPIKeyState(ctx, db, nil, trinitys[0].UUID, apiKeyActive)

	// Everything of one user, and then of everyone. Works for users without any too.
	for _, test := range []struct {
		name   string
		change func() *genutil.Problem
		neo    []string
		trin   []string
	}{
		{"pause nobody's", func() *genutil.Problem { return PauseAllAPIKeys(ctx, db, &nobody.UUID) }, []string{"A ACTIVE", "B PAUSED", "C ACTIVE"}, []string{"D ACTIVE"}},
		{"pause own", func() *genutil.Problem { return PauseAllAPIKeys(ctx, db, &neo.UUID) }, []string{"A PAUSED", "B PAUSED", "C PAUSED"}, []string{"D ACTIVE"}},
		{"pause everyone's", func() *genutil.Problem { return PauseAllAPIKeys(ctx, db, nil) }, []string{"A PAUSED", "B PAUSED", "C PAUSED"}, []string{"D PAUSED"}},
		{"delete one", func() *genutil.Problem { _, problem := DeleteAPIKey(ctx, db, nil, neos[1].UUID); return problem }, []string{"A PAUSED", "C PAUSED"}, []string{"D PAUSED"}},
		{"delete own", func() *genutil.Problem { return DeleteAllAPIKeys(ctx, db, &trinity.UUID) }, []string{"A PAUSED", "C PAUSED"}, nil},
		{"delete everyone's", func() *genutil.Problem { return DeleteAllAPIKeys(ctx, db, nil) }, nil, nil},
		{"pause none", func() *genutil.Problem { return PauseAllAPIKeys(ctx, db, nil) }, nil, nil},
	} {
		if problem := test.change(); problem != nil {
			t.Errorf("%s: %v", test.name, problem)
		}
		checkAPIKeys(t, db, neo.UUID, test.name, test.neo...)
		checkAPIKeys(t, db, trinity.UUID, test.name, test.trin...)
	}
	// Empty lists aren't duplicates either, and can be added to
	addAPIKeys(t, db, neo.UUID, "New")
	addAPIKeys(t, db, trinity.UUID, "New")
}

// TestChangeAPIKeysAtOnce checks that changing one doesn't overwrite the change of another
//
// # Parameters
//
//   - t:
func TestChangeAPIKeysAtOnce(t *testing.T) {
	db := mongotest.NewDB(t)
	neo := newUser("neo", genuser.State_ACTIVE)
	register(t, db, neo)
	keys := addAPIKeys(t, db, neo.UUID, "A", "B", "C", "D")
	var wg sync.WaitGroup
	for i, key := range keys[:3] {
		wg.Go(func() {
			for round := range 20 {
				// Ends with A and C paused, and B active
				state := []genapikey.ApiKeyState{apiKeyActive, apiKeyPaused}[(round+i)%2]
				if _, problem := SetAPIKeyState(t.Context(), db, &neo.UUID, key.UUID, state); problem != nil {
					t.Error(problem)
				}
			}
		})
	}
	wg.Go(func() {
		if _, problem := DeleteAPIKey(t.Context(), db, &neo.UUID, keys[3].UUID); problem != nil {
			t.Error(problem)
		}
	})
	wg.Wait()
	checkAPIKeys(t, db, neo.UUID, "at once", "A PAUSED", "B ACTIVE", "C PAUSED")
}

// TestAPIKeysOfChangedUsers checks what happens to the API keys when their user changes
//
// # Parameters
//
//   - t:
func TestAPIKeysOfChangedUsers(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	neo := newUser("neo", genuser.State_ACTIVE)
	register(t, db, neo)
	addAPIKeys(t, db, neo.UUID, "A")

	if problem := ChangeUserPassword(ctx, db, neo.UUID, "new hash"); problem != nil {
		t.Error(problem)
	}
	checkAPIKeys(t, db, neo.UUID, "new password", "A ACTIVE")
	for _, step := range []struct {
		from, to genuser.State
		want     []string
	}{
		{genuser.State_ACTIVE, genuser.State_DISABLED, []string{"A ACTIVE"}},
		{genuser.State_DISABLED, genuser.State_ACTIVE, []string{"A ACTIVE"}},
		{genuser.State_ACTIVE, genuser.State_DELETED, nil},
	} {
		if _, problem := UpdateUserState(ctx, db, neo.UUID, step.from, step.to); problem != nil {
			t.Error(problem)
		}
		checkAPIKeys(t, db, neo.UUID, step.to.String(), step.want...)
	}
}

// TestReadAPIKeys checks that lists of users never have a hash of an API key, and that
// looking one up uses the index
//
// # Parameters
//
//   - t:
func TestReadAPIKeys(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	// Not in the order of their usernames
	trinity, neo, tank := newUser("trinity", genuser.State_DISABLED), newUser("neo", genuser.State_ACTIVE), newUser("tank", genuser.State_ACTIVE)
	full := newAPIKey("Full")
	full.Description, full.Expiration = "By the door", new(int64(5))
	trinity.APIKeys = []user.APIKey{full}
	for _, dbUser := range []user.DBUser{trinity, neo, tank} {
		register(t, db, dbUser)
	}
	keys := addAPIKeys(t, db, neo.UUID, "Second", "First")

	owners, problem := GetUsersWithAPIKeys(ctx, db)
	if problem != nil {
		t.Fatal(problem)
	}
	var got []string
	for _, owner := range owners {
		for _, key := range owner.APIKeys {
			got = append(got, owner.Username+" "+key.Name)
			if key.HashedSecret != "" {
				t.Errorf("%s has a hash", key.Name)
			}
		}
		if owner.HashedPassword != "" {
			t.Errorf("%s has a password hash", owner.Username)
		}
	}
	if want := []string{"neo Second", "neo First", "trinity Full"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := owners[1].APIKeys[0]; got.UUID != full.UUID || got.Description != full.Description || *got.Expiration != 5 || got.State != apiKeyActive || got.Created != full.Created || owners[1].UUID != trinity.UUID {
		t.Errorf("got %+v, want %+v", got, full)
	}

	found, _ := SearchUsers(ctx, db, "", 10, []genuser.State{genuser.State_ACTIVE, genuser.State_DISABLED})
	if len(found) != 3 {
		t.Errorf("found %d users", len(found))
	}
	for _, match := range found {
		if match.APIKeys != nil {
			t.Errorf("a search has the API keys of %s", match.Username)
		}
	}

	if owner, problem := FindUserByAPIKey(ctx, db, keys[1].UUID); problem != nil || owner.UUID != neo.UUID {
		t.Errorf("by API key: got %v, %v", owner, problem)
	}
	if owner, problem := FindUserByAPIKey(ctx, db, uuid.New()); problem != nil || owner != nil {
		t.Errorf("unknown API key: got %v, %v", owner, problem)
	}

	// The same filters as in the functions
	for name, filter := range map[string]bson.M{
		"look up": {apiKeyUUIDField: keys[0].UUID}, "own": ownedBy(&neo.UUID, bson.M{apiKeyUUIDField: keys[0].UUID}), "everyone": hasAPIKeys(nil),
	} {
		plan, err := db.RunCommand(ctx, bson.D{{Key: "explain", Value: bson.D{{Key: "find", Value: user.Collection}, {Key: "filter", Value: filter}}}, {Key: "verbosity", Value: "queryPlanner"}}).Raw()
		if err != nil {
			t.Fatal(err)
		}
		if winning := plan.Lookup("queryPlanner", "winningPlan").String(); strings.Contains(winning, "COLLSCAN") || !strings.Contains(winning, "IXSCAN") && !strings.Contains(winning, "IDHACK") {
			t.Errorf("%s doesn't use an index: %s", name, winning)
		}
	}
}
