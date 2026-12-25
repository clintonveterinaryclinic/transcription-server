package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/google/uuid"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestUserNotFoundField checks that admin requests name the user_uuid field when
// the user doesn't exist, and that requests without that field don't
//
// # Parameters
//
//   - t:
func TestUserNotFoundField(t *testing.T) {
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
