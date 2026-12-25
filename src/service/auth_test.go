package service

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"

	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestPasswordAttempts checks that users are locked out after too many wrong
// passwords, and how they can be unlocked
//
// # Parameters
//
//   - t:
func TestPasswordAttempts(t *testing.T) {
	if os.Getenv("MONGO_REPLICA_URIS") == "" {
		t.Skip("MONGO_REPLICA_URIS is not set, skipping tests that need MongoDB")
	}
	cfg := config.GetServerConfig()
	client := mongowrap.GetClient(cfg, model.NewRegistry())
	db := client.Database("service_test_" + uuid.NewString())
	t.Cleanup(func() {
		// t.Context() is already canceled during cleanup
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(ctx); err != nil {
			t.Errorf("unable to drop %s: %v", db.Name(), err)
		}
		client.Disconnect(ctx)
	})
	user.ApplyIndexes(t.Context(), db)

	const password = "Passw0rd!"
	hashed, err := util.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	addUser := func(t *testing.T, username string, state genuser.State) uuid.UUID {
		dbUser := user.DBUser{UUID: uuid.New(), Username: username, HashedPassword: hashed, State: state, Sessions: []user.Session{}}
		if problems := repository.RegisterUser(t.Context(), db, dbUser); problems != nil {
			t.Fatal(problems)
		}
		return dbUser.UUID
	}
	// Returns the message, or nothing if they logged in
	login := func(t *testing.T, username, password string) string {
		response := SvcLogin(t.Context(), db, &gennoauth.LoginRequest{Public: &gennoauth.LoginRequest_Username{Username: username}, Password: password})
		if response.GetSessionToken() != "" {
			return ""
		}
		return response.GetProblems().GetProblems()[0].GetMessage()
	}
	wrong := makeInvalidCredsProblemList(genutil.Field_USERNAME, "username").Problems[0].Message
	locked := makeLockedOutProblemList().Problems[0].Message
	notActive := makeNotActiveProblemList().Problems[0].Message
	expect := func(t *testing.T, name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	attempts := func(t *testing.T, userUUID uuid.UUID) int {
		dbUser, problem := repository.FindUserByUUID(t.Context(), db, userUUID)
		if problem != nil || dbUser == nil {
			t.Fatalf("unable to find user: %v", problem)
		}
		return dbUser.PasswordAttempts
	}

	t.Run("reset by logging in", func(t *testing.T) {
		userUUID := addUser(t, "neo", genuser.State_ACTIVE)
		for range 2 {
			for range cfg.MaxPasswordAttempts - 1 {
				expect(t, "wrong password", login(t, "neo", "wrong"), wrong)
			}
			if got := attempts(t, userUUID); got != cfg.MaxPasswordAttempts-1 {
				t.Errorf("got %d attempts, want %d", got, cfg.MaxPasswordAttempts-1)
			}
			expect(t, "last attempt", login(t, "neo", password), "")
			if got := attempts(t, userUUID); got != 0 {
				t.Errorf("got %d attempts after logging in, want 0", got)
			}
		}
	})

	t.Run("locked out", func(t *testing.T) {
		userUUID, admin := addUser(t, "trinity", genuser.State_ACTIVE), &user.DBUser{Username: "admin"}
		addUser(t, "morpheus", genuser.State_ACTIVE)
		for range cfg.MaxPasswordAttempts {
			expect(t, "wrong password", login(t, "trinity", "wrong"), wrong)
		}
		expect(t, "locked, wrong password", login(t, "trinity", "wrong"), locked)
		expect(t, "locked, right password", login(t, "trinity", password), locked)
		if got := attempts(t, userUUID); got != cfg.MaxPasswordAttempts {
			t.Errorf("got %d attempts, want %d", got, cfg.MaxPasswordAttempts)
		}
		expect(t, "another user", login(t, "morpheus", password), "")

		response := SvcResetPasswordAttempts(t.Context(), db, admin, &genuser.ResetPasswordAttemptsRequest{UserUuid: userUUID.String()})
		if response.Problems != nil {
			t.Errorf("unexpected problems: %v", response.Problems)
		}
		expect(t, "after reset", login(t, "trinity", password), "")
	})

	t.Run("at once", func(t *testing.T) {
		addUser(t, "tank", genuser.State_ACTIVE)
		var checked atomic.Int64
		var wg sync.WaitGroup
		for range cfg.MaxPasswordAttempts * 4 {
			wg.Go(func() {
				if login(t, "tank", "wrong") == wrong {
					checked.Add(1)
				}
			})
		}
		wg.Wait()
		if got := checked.Load(); got != int64(cfg.MaxPasswordAttempts) {
			t.Errorf("%d passwords were checked, want %d", got, cfg.MaxPasswordAttempts)
		}
	})

	t.Run("right password but not approved", func(t *testing.T) {
		addUser(t, "mouse", genuser.State_PENDING_APPROVAL)
		for range cfg.MaxPasswordAttempts + 1 {
			expect(t, "pending", login(t, "mouse", password), notActive)
		}
	})

	t.Run("user from before this field", func(t *testing.T) {
		userUUID := addUser(t, "dozer", genuser.State_ACTIVE)
		if _, err := db.Collection(user.Collection).UpdateOne(t.Context(), bson.M{"_id": userUUID}, bson.M{"$unset": bson.M{"password_attempts": ""}}); err != nil {
			t.Fatal(err)
		}
		expect(t, "wrong password", login(t, "dozer", "wrong"), wrong)
		if got := attempts(t, userUUID); got != 1 {
			t.Errorf("got %d attempts, want 1", got)
		}
	})
}
