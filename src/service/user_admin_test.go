package service

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"

	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// testDB makes an empty database that is dropped after the test. Skips the test
// if there is no MongoDB.
func testDB(t *testing.T) *mongo.Database {
	t.Helper()
	if os.Getenv("MONGO_REPLICA_URIS") == "" {
		t.Skip("MONGO_REPLICA_URIS is not set, skipping tests that need MongoDB")
	}
	client := mongowrap.GetClient(config.GetServerConfig(), model.NewRegistry())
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
	return db
}

// TestUserNotFoundField checks that admin requests name the user_uuid field when
// the user doesn't exist, and that requests without that field don't
//
// # Parameters
//
//   - t:
func TestUserNotFoundField(t *testing.T) {
	db := testDB(t)
	ctx, admin, missing := t.Context(), &user.DBUser{Username: "admin"}, uuid.New()
	id := missing.String()
	for _, test := range []struct {
		name     string
		problems *genutil.ProblemList
		field    genutil.Field
	}{
		{"UpdateUser", SvcUpdateUser(ctx, db, admin, &genuser.UpdateUserRequest{UserUuid: id, FirstName: new("Thomas")}).GetProblems(), genutil.Field_USER_UUID},
		{"ChangeUserPassword", SvcChangeUserPassword(ctx, db, admin, &genuser.ChangeUserPasswordRequest{UserUuid: id, Password: "Passw0rd!"}).GetProblems(), genutil.Field_USER_UUID},
		{"ResetPasswordAttempts", SvcResetPasswordAttempts(ctx, db, admin, &genuser.ResetPasswordAttemptsRequest{UserUuid: id}).GetProblems(), genutil.Field_USER_UUID},
		{"UpdateUserState", SvcUpdateUserState(ctx, db, admin, &genuser.UpdateUserStateRequest{UserUuid: id, State: new(genuser.State_ACTIVE)}).GetProblems(), genutil.Field_USER_UUID},
		{"UpdateUserPermissions", SvcUpdateUserPermissions(ctx, db, admin, &genuser.UpdateUserPermissionsRequest{UserUuid: id, Privileges: new(genuser.Privileges_STAFF)}).GetProblems(), genutil.Field_USER_UUID},
		// The user doesn't send their own uuid
		{"UpdateMyDetails", SvcUpdateMyDetails(ctx, db, missing, &genuser.UpdateMyDetailsRequest{FirstName: new("Thomas")}).GetProblems(), genutil.Field_NO_FIELD},
	} {
		problems := test.problems.GetProblems()
		if len(problems) != 1 || problems[0].GetProblemType() != genutil.ProblemType_NOT_FOUND || problems[0].GetField() != test.field {
			t.Errorf("%s: got %v, want NOT_FOUND on field %s", test.name, problems, test.field)
		}
	}
}

// TestRegisterUser checks what new users start with, and that every problem is
// returned at once with its field
//
// # Parameters
//
//   - t:
func TestRegisterUser(t *testing.T) {
	db, admin := testDB(t), &user.DBUser{Username: "admin"}
	request := &genuser.RegisterUserRequest{Username: " Neo ", FirstName: "Thomas", LastName: "Anderson", UserCode: new(int32(42)), Password: "Passw0rd!", Privileges: new(genuser.Privileges_DOCTOR)}

	got := SvcRegisterUser(t.Context(), db, admin, request).GetUser()
	if got.GetUsername() != "neo" || got.GetUserCode() != 42 || got.GetState() != genuser.State_ACTIVE || got.GetPrivileges() != genuser.Privileges_DOCTOR {
		t.Errorf("got %v", got)
	}

	for name, test := range map[string]struct {
		request *genuser.RegisterUserRequest
		fields  []genutil.Field
	}{
		"blank": {&genuser.RegisterUserRequest{}, []genutil.Field{genutil.Field_USERNAME, genutil.Field_FIRST_NAME, genutil.Field_LAST_NAME, genutil.Field_PRIVILEGES, genutil.Field_PASSWORD}},
		"unknown privileges": {
			&genuser.RegisterUserRequest{Username: "tank", FirstName: "Tank", LastName: "Operator", Password: "Passw0rd!", Privileges: new(genuser.Privileges(99))},
			[]genutil.Field{genutil.Field_PRIVILEGES},
		},
		"taken": {request, []genutil.Field{genutil.Field_USERNAME, genutil.Field_USER_CODE}},
	} {
		response := SvcRegisterUser(t.Context(), db, admin, test.request)
		var fields []genutil.Field
		for _, problem := range response.GetProblems().GetProblems() {
			fields = append(fields, problem.GetField())
		}
		if response.GetUser() != nil || !slices.Equal(fields, test.fields) {
			t.Errorf("%s: got %v, want problems with %v", name, response, test.fields)
		}
	}
}

// TestMakeFirstAdmin checks that the admin from the config is only made when
// there are no admins, and can log in
//
// # Parameters
//
//   - t:
func TestMakeFirstAdmin(t *testing.T) {
	db, cfg := testDB(t), *config.GetServerConfig()
	exists := func(username string) bool {
		found, problem := repository.FindByUsername(t.Context(), db, username)
		if problem != nil {
			t.Fatal(problem)
		}
		return found != nil
	}

	cfg.FirstAdminUsername, cfg.FirstAdminPassword = "", ""
	if problems := MakeFirstAdmin(t.Context(), db, &cfg); problems != nil {
		t.Errorf("not configured: %v", problems)
	}
	cfg.FirstAdminUsername = "first"
	if problems := MakeFirstAdmin(t.Context(), db, &cfg); problems == nil || exists("first") {
		t.Errorf("made an admin without a password")
	}

	cfg.FirstAdminPassword = "Passw0rd!"
	if problems := MakeFirstAdmin(t.Context(), db, &cfg); problems != nil {
		t.Fatal(problems)
	}
	login := SvcLogin(t.Context(), db, &gennoauth.LoginRequest{Public: &gennoauth.LoginRequest_Username{Username: "first"}, Password: "Passw0rd!"})
	if login.GetSessionToken() == "" {
		t.Errorf("the first admin can't log in: %v", login)
	}

	cfg.FirstAdminUsername = "second"
	if problems := MakeFirstAdmin(t.Context(), db, &cfg); problems != nil || exists("second") {
		t.Errorf("made another admin, problems: %v", problems)
	}
}
