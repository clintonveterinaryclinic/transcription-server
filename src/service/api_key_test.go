package service

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// addKeyOwner saves an active user, who is logged in with the session token "token"
func addKeyOwner(t *testing.T, db *mongo.Database, username string, privileges genuser.Privileges) *user.DBUser {
	t.Helper()
	owner := user.DBUser{UUID: uuid.New(), Username: username, State: genuser.State_ACTIVE, Privileges: &privileges, Sessions: []user.Session{
		{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Unix() + 60}}}
	if problems := repository.RegisterUser(t.Context(), db, owner); problems != nil {
		t.Fatal(problems)
	}
	return &owner
}

// createAPIKey makes an API key that never expires
func createAPIKey(t *testing.T, db *mongo.Database, owner *user.DBUser, name string) *genapikey.CreatedApiKey {
	t.Helper()
	created := SvcCreateAPIKey(t.Context(), db, owner, &genapikey.CreateApiKeyRequest{Name: name, Expires: &genapikey.CreateApiKeyRequest_Never{Never: true}}).GetCreated()
	if created == nil {
		t.Fatalf("unable to make %s", name)
	}
	return created
}

// TestCreateAPIKey checks the fields of new API keys, and that the key itself isn't saved
//
// # Parameters
//
//   - t:
func TestCreateAPIKey(t *testing.T) {
	db, cfg := mongotest.NewDB(t), config.GetServerConfig()
	neo := addKeyOwner(t, db, "neo", genuser.Privileges_NONE)
	expires := func(at int64) *genapikey.CreateApiKeyRequest_Expiration {
		return &genapikey.CreateApiKeyRequest_Expiration{Expiration: at}
	}
	never, now := &genapikey.CreateApiKeyRequest_Never{Never: true}, time.Now().Unix()

	for name, test := range map[string]struct {
		req  *genapikey.CreateApiKeyRequest
		want []genutil.Field
	}{
		"nothing": {&genapikey.CreateApiKeyRequest{}, []genutil.Field{genutil.Field_NAME, genutil.Field_EXPIRATION}},
		"everything": {&genapikey.CreateApiKeyRequest{Name: strings.Repeat("a", cfg.APIKeyNameMaxLen+1), Description: new(strings.Repeat("a", cfg.APIKeyDescriptionMaxLen+1)), Expires: expires(now)},
			[]genutil.Field{genutil.Field_NAME, genutil.Field_DESCRIPTION, genutil.Field_EXPIRATION}},
		"blank name":   {&genapikey.CreateApiKeyRequest{Name: "  ", Expires: never}, []genutil.Field{genutil.Field_NAME}},
		"in the past":  {&genapikey.CreateApiKeyRequest{Name: "Button", Expires: expires(-1)}, []genutil.Field{genutil.Field_EXPIRATION}},
		"never: false": {&genapikey.CreateApiKeyRequest{Name: "Button", Expires: &genapikey.CreateApiKeyRequest_Never{}}, []genutil.Field{genutil.Field_EXPIRATION}},
		// This would be in the past after converting it to a time.Time
		"too far": {&genapikey.CreateApiKeyRequest{Name: "Button", Expires: expires(1<<63 - 1)}, []genutil.Field{genutil.Field_EXPIRATION}},
	} {
		checkFields(t, name, SvcCreateAPIKey(t.Context(), db, neo, test.req).GetProblems(), test.want...)
	}

	created := SvcCreateAPIKey(t.Context(), db, neo, &genapikey.CreateApiKeyRequest{Name: " Exam 1 button ", Description: new(" By the door "), Expires: expires(now + 100)}).GetCreated()
	details := created.GetDetails()
	if details.GetName() != "Exam 1 button" || details.GetDescription() != "By the door" || details.GetState() != genapikey.ApiKeyState_ACTIVE ||
		details.GetExpiration() != now+100 || details.GetCreated() < now || details.GetOwnerUuid() != neo.UUID.String() || details.GetOwnerUsername() != "neo" {
		t.Errorf("got %v", details)
	}
	id, secret, _ := strings.Cut(created.GetKey(), ".")
	if id != details.GetUuid() || len(secret) != cfg.APIKeyLen {
		t.Errorf("the key has %s and %d characters", id, len(secret))
	}
	blank := SvcCreateAPIKey(t.Context(), db, neo, &genapikey.CreateApiKeyRequest{Name: "Exam 1 button", Description: new("  "), Expires: never}).GetCreated().GetDetails()
	if blank == nil || blank.Description != nil || blank.Expiration != nil {
		t.Errorf("without a description or expiration: got %v", blank)
	}

	saved, err := db.Collection(user.Collection).FindOne(t.Context(), bson.M{"_id": neo.UUID}).Raw()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved.String(), secret) || strings.Contains(saved.String(), *util.QuickInsecureHash(secret)) {
		t.Error("the secret is in the database")
	}
	current, _ := repository.FindUserByUUID(t.Context(), db, neo.UUID)
	if hash := current.APIKeys[0].HashedSecret; !strings.HasPrefix(hash, "$2a$"+strconv.Itoa(cfg.PasswordHashCost)) || !util.PasswordAndHashAreEqual(secret, hash) {
		t.Errorf("the hash is %q", hash)
	}

	withExpiration := SvcGetThisAPIKeyDetails(current, current.APIKeys[0].UUID)
	if left := withExpiration.GetSecondsLeft(); left < 90 || left > 100 || withExpiration.GetApiKey().GetUuid() != id {
		t.Errorf("details: got %v", withExpiration)
	}
	if withoutExpiration := SvcGetThisAPIKeyDetails(current, current.APIKeys[1].UUID); withoutExpiration.GetApiKey() == nil || withoutExpiration.SecondsLeft != nil {
		t.Errorf("details of one that never expires: got %v", withoutExpiration)
	}

	for range cfg.MaxAPIKeys - 2 {
		createAPIKey(t, db, neo, "Button")
	}
	tooMany := SvcCreateAPIKey(t.Context(), db, neo, &genapikey.CreateApiKeyRequest{Name: "Button", Expires: never}).GetProblems().GetProblems()
	if len(tooMany) != 1 || tooMany[0].GetProblemType() != genutil.ProblemType_UNAVAILABLE || tooMany[0].Field != nil {
		t.Errorf("too many: got %v", tooMany)
	}
}

// TestChangeAPIKey checks the problems of pausing, resuming, and deleting, and whose API
// keys can be changed
//
// # Parameters
//
//   - t:
func TestChangeAPIKey(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	neo, admin := addKeyOwner(t, db, "neo", genuser.Privileges_NONE), addKeyOwner(t, db, "admin", genuser.Privileges_ADMIN)
	id := createAPIKey(t, db, neo, "Button").GetDetails().GetUuid()

	pause := func(dbUser *user.DBUser, scope APIKeyScope, id string) (*genapikey.ApiKey, *genutil.ProblemList) {
		response := SvcPauseAPIKey(ctx, db, dbUser, scope, &genapikey.PauseApiKeyRequest{ApiKeyUuid: id})
		return response.GetApiKey(), response.GetProblems()
	}
	resume := func(dbUser *user.DBUser, scope APIKeyScope, id string) (*genapikey.ApiKey, *genutil.ProblemList) {
		response := SvcResumeAPIKey(ctx, db, dbUser, scope, &genapikey.ResumeApiKeyRequest{ApiKeyUuid: id})
		return response.GetApiKey(), response.GetProblems()
	}
	remove := func(dbUser *user.DBUser, scope APIKeyScope, id string) (*genapikey.ApiKey, *genutil.ProblemList) {
		problem := SvcDeleteAPIKey(ctx, db, dbUser, scope, &genapikey.DeleteApiKeyRequest{ApiKeyUuid: id}).GetProblem()
		if problem == nil {
			return nil, nil
		}
		return nil, util.ProblemToProblemList(problem)
	}
	for name, change := range map[string]func(*user.DBUser, APIKeyScope, string) (*genapikey.ApiKey, *genutil.ProblemList){"pause": pause, "resume": resume, "delete": remove} {
		_, invalid := change(neo, OwnAPIKeys, "x")
		_, unknown := change(admin, EveryonesAPIKeys, uuid.NewString())
		// Admins have to use the other service for this too
		_, others := change(admin, OwnAPIKeys, id)
		for problem, want := range map[*genutil.ProblemList]genutil.ProblemType{
			invalid: genutil.ProblemType_INVALID_INPUT, unknown: genutil.ProblemType_NOT_FOUND, others: genutil.ProblemType_NOT_FOUND,
		} {
			checkFields(t, name, problem, genutil.Field_API_KEY_UUID)
			if got := problem.GetProblems()[0].GetProblemType(); got != want {
				t.Errorf("%s: got %s, want %s", name, got, want)
			}
		}
	}

	for _, step := range []struct {
		change func(*user.DBUser, APIKeyScope, string) (*genapikey.ApiKey, *genutil.ProblemList)
		by     *user.DBUser
		scope  APIKeyScope
		want   genapikey.ApiKeyState
	}{
		{resume, neo, OwnAPIKeys, genapikey.ApiKeyState_ACTIVE},
		{pause, neo, OwnAPIKeys, genapikey.ApiKeyState_PAUSED},
		{pause, neo, OwnAPIKeys, genapikey.ApiKeyState_PAUSED},
		{resume, admin, EveryonesAPIKeys, genapikey.ApiKeyState_ACTIVE},
		{pause, admin, EveryonesAPIKeys, genapikey.ApiKeyState_PAUSED},
	} {
		if got, problems := step.change(step.by, step.scope, id); got.GetState() != step.want || got.GetOwnerUsername() != "neo" || problems != nil {
			t.Errorf("%s: got %v, %v, want %s", step.by.Username, got, problems, step.want)
		}
	}
	if _, problems := remove(admin, EveryonesAPIKeys, id); problems != nil {
		t.Errorf("delete: got %v", problems)
	}
}

// TestGetUserFromAPIKey checks everything that makes an API key not work, also when its
// secret was already checked before
//
// # Parameters
//
//   - t:
func TestGetUserFromAPIKey(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	neo := addKeyOwner(t, db, "neo", genuser.Privileges_STAFF)
	created := createAPIKey(t, db, neo, "Button")
	key, id := created.GetKey(), uuid.MustParse(created.GetDetails().GetUuid())
	otherID, otherSecret, _ := strings.Cut(createAPIKey(t, db, neo, "Other").GetKey(), ".")
	set := func(fields bson.M) {
		t.Helper()
		if _, err := db.Collection(user.Collection).UpdateOne(ctx, bson.M{"api_keys.api_key_uuid": id}, bson.M{"$set": fields}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, key string, works bool) {
		t.Helper()
		found, credential, problem := GetUserFromAPIKey(ctx, db, key)
		if problem != nil {
			t.Errorf("%s: got %v", name, problem)
		}
		if works && (found == nil || found.UUID != neo.UUID || credential != user.Credential{APIKeyUUID: id}) {
			t.Errorf("%s: got %v, %v", name, found, credential)
		}
		if !works && (found != nil || credential != user.Credential{}) {
			t.Errorf("%s: it works", name)
		}
	}

	// Before and after the right one is remembered
	for range 2 {
		for name, wrong := range map[string]string{
			"empty": "", "only the UUID": id.String(), "no secret": id.String() + ".", "only a secret": otherSecret, "not a UUID": "x." + otherSecret,
			"wrong secret": key[:len(key)-1] + "~", "secret of another one": id.String() + "." + otherSecret, "UUID of another one": otherID + key[36:],
			"unknown": uuid.NewString() + key[36:], "more after it": key + "a", "much more after it": key + strings.Repeat("a", 100), "in another case": strings.ToUpper(key),
		} {
			check(name, wrong, false)
		}
		check("right", key, true)
	}

	set(bson.M{"api_keys.$.state": genapikey.ApiKeyState_PAUSED})
	check("paused", key, false)
	set(bson.M{"api_keys.$.state": genapikey.ApiKeyState_ACTIVE, "api_keys.$.expiration": time.Now().Unix() + 60})
	check("resumed", key, true)
	set(bson.M{"api_keys.$.expiration": time.Now().Unix()})
	check("expired", key, false)
	set(bson.M{"api_keys.$.expiration": time.Now().Unix() + 60})
	for _, state := range []genuser.State{genuser.State_DISABLED, genuser.State_DELETED, genuser.State_PENDING_APPROVAL} {
		set(bson.M{"state": state})
		check(state.String(), key, false)
	}
	set(bson.M{"state": genuser.State_ACTIVE, "privileges": genuser.Privileges_NONE})
	if found, _, _ := GetUserFromAPIKey(ctx, db, key); found == nil || found.HasPrivileges(genuser.Privileges_GUEST) {
		t.Errorf("lower privileges: got %v", found)
	}
	set(bson.M{"api_keys.$.hashed_secret": "another hash"})
	check("another hash", key, false)
	SvcDeleteAllAPIKeys(ctx, db, neo, OwnAPIKeys)
	check("deleted", key, false)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if found, _, problem := GetUserFromAPIKey(canceled, db, key); found != nil || problem.GetProblemType() != genutil.ProblemType_SERVER_ERROR {
		t.Errorf("without a database: got %v, %v", found, problem)
	}
}

// TestSecretCache checks what is remembered, also with many requests at once
//
// # Parameters
//
//   - t:
func TestSecretCache(t *testing.T) {
	const limit = 3
	cache := secretCache{checked: map[uuid.UUID]checkedSecret{}, limit: limit}
	hash := func(secret string) string {
		hashed, err := util.HashPassword(secret)
		if err != nil {
			t.Fatal(err)
		}
		return hashed
	}
	id, right := uuid.New(), hash("right")

	if cache.isRight(id, "wrong", right) || len(cache.checked) != 0 {
		t.Errorf("a wrong secret was remembered: %v", cache.checked)
	}
	if !cache.isRight(id, "right", right) || len(cache.checked) != 1 {
		t.Errorf("the right secret wasn't remembered: %v", cache.checked)
	}
	remembered := cache.checked[id]
	if cache.isRight(id, "wrong", right) || cache.checked[id] != remembered {
		t.Error("a wrong secret replaced the right one")
	}
	// Only counts for the hash it was checked with
	if cache.isRight(id, "right", hash("changed")) {
		t.Error("the secret is still right with another hash")
	}

	// It would take 100 seconds with bcrypt
	start := time.Now()
	for range 2000 {
		if !cache.isRight(id, "right", right) {
			t.Fatal("it was forgotten")
		}
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("checking it again takes too long: %s", took)
	}

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			id := uuid.New()
			for range 3 {
				if !cache.isRight(id, "right", right) || cache.isRight(id, "wrong"+strconv.Itoa(i), right) {
					t.Error("got the wrong answer")
				}
			}
		})
	}
	wg.Wait()
	if len(cache.checked) != limit {
		t.Errorf("%d are remembered, want %d", len(cache.checked), limit)
	}
}

// TestWatchWithAPIKey checks that a stream ends as soon as its API key can't be used
//
// # Parameters
//
//   - t:
func TestWatchWithAPIKey(t *testing.T) {
	db := mongotest.NewDB(t)
	for name, test := range map[string]struct {
		expiresIn int64
		change    func(ctx context.Context, owner *user.DBUser, id string)
	}{
		"paused": {60, func(ctx context.Context, owner *user.DBUser, id string) {
			SvcPauseAPIKey(ctx, db, owner, OwnAPIKeys, &genapikey.PauseApiKeyRequest{ApiKeyUuid: id})
		}},
		"all paused": {60, func(ctx context.Context, owner *user.DBUser, id string) {
			SvcPauseAllAPIKeys(ctx, db, owner, EveryonesAPIKeys)
		}},
		"deleted": {60, func(ctx context.Context, owner *user.DBUser, id string) {
			SvcDeleteAPIKey(ctx, db, owner, OwnAPIKeys, &genapikey.DeleteApiKeyRequest{ApiKeyUuid: id})
		}},
		"owner disabled": {60, func(ctx context.Context, owner *user.DBUser, id string) {
			repository.UpdateUserState(ctx, db, owner.UUID, genuser.State_ACTIVE, genuser.State_DISABLED)
		}},
		"expired": {2, func(context.Context, *user.DBUser, string) {}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			owner := addKeyOwner(t, db, "u"+uuid.NewString()[:8], genuser.Privileges_NONE)
			details := SvcCreateAPIKey(ctx, db, owner, &genapikey.CreateApiKeyRequest{Name: "Button", Expires: &genapikey.CreateApiKeyRequest_Expiration{Expiration: time.Now().Unix() + test.expiresIn}}).GetCreated().GetDetails()
			owner, _ = repository.FindUserByUUID(ctx, db, owner.UUID)

			sent, ended := make(chan struct{}, 10), make(chan error, 1)
			go func() {
				ended <- SvcWatchMyDetails(ctx, db, owner, user.Credential{APIKeyUUID: uuid.MustParse(details.GetUuid())}, func(*genuser.WatchMyDetailsResponse) error {
					sent <- struct{}{}
					return nil
				})
			}()
			<-sent
			// Another session of the same user doesn't count
			if problem := repository.RemoveAllSessions(ctx, db, owner.UUID); problem != nil {
				t.Error(problem)
			}
			select {
			case err := <-ended:
				t.Fatalf("it ended before the change: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
			test.change(ctx, owner, details.GetUuid())
			if err := <-ended; status.Code(err) != codes.Unauthenticated {
				t.Errorf("got %v", err)
			}
		})
	}
}

// TestWatchAPIKeys checks what users and admins get to see, and that an admin only gets
// the API keys of everyone for as long as they are one
//
// # Parameters
//
//   - t:
func TestWatchAPIKeys(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// Not in the order of their usernames
	trinity, admin, neo := addKeyOwner(t, db, "trinity", genuser.Privileges_NONE), addKeyOwner(t, db, "admin", genuser.Privileges_ADMIN), addKeyOwner(t, db, "neo", genuser.Privileges_NONE)

	type watcher struct {
		responses chan []string
		ended     chan error
	}
	watch := func(dbUser *user.DBUser, scope APIKeyScope) watcher {
		w := watcher{make(chan []string, 20), make(chan error, 1)}
		go func() {
			w.ended <- SvcWatchAPIKeys(ctx, db, dbUser, withToken, scope, func(response *genapikey.WatchApiKeysResponse) error {
				var got []string
				for _, key := range response.ApiKeys {
					got = append(got, key.OwnerUsername+" "+key.Name+" "+key.State.String())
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

	all, own := watch(admin, EveryonesAPIKeys), watch(neo, OwnAPIKeys)
	next("admin at the start", all)
	next("neo at the start", own)

	// The changes of others may not be mistaken for changes to the admin
	createAPIKey(t, db, trinity, "T")
	next("admin", all, "trinity T ACTIVE")
	createAPIKey(t, db, neo, "B")
	next("admin", all, "neo B ACTIVE", "trinity T ACTIVE")
	next("neo", own, "neo B ACTIVE")
	createAPIKey(t, db, neo, "A")
	next("admin", all, "neo B ACTIVE", "neo A ACTIVE", "trinity T ACTIVE")
	next("neo", own, "neo B ACTIVE", "neo A ACTIVE")
	SvcPauseAllAPIKeys(ctx, db, neo, OwnAPIKeys)
	next("admin", all, "neo B PAUSED", "neo A PAUSED", "trinity T ACTIVE")
	next("neo", own, "neo B PAUSED", "neo A PAUSED")
	// Still in the list
	if _, problem := repository.UpdateUserState(ctx, db, trinity.UUID, genuser.State_ACTIVE, genuser.State_DISABLED); problem != nil {
		t.Error(problem)
	}
	SvcDeleteAllAPIKeys(ctx, db, neo, OwnAPIKeys)
	next("admin", all, "trinity T ACTIVE")
	next("neo", own)
	SvcDeleteAllAPIKeys(ctx, db, admin, EveryonesAPIKeys)
	next("admin", all)

	if _, err := db.Collection(user.Collection).UpdateByID(ctx, admin.UUID, bson.M{"$set": bson.M{"privileges": genuser.Privileges_DOCTOR}}); err != nil {
		t.Fatal(err)
	}
	if err := <-all.ended; status.Code(err) != codes.PermissionDenied {
		t.Errorf("not an admin anymore: got %v", err)
	}
	if err := <-watch(neo, EveryonesAPIKeys).ended; status.Code(err) != codes.PermissionDenied {
		t.Errorf("never an admin: got %v", err)
	}
}
