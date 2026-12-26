package apikey

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/grpc/apikeyadmin"
	"github.com/clintonveterinaryclinic/transcription-server/src/grpc/auth"
	grpcroom "github.com/clintonveterinaryclinic/transcription-server/src/grpc/room"
	grpcuser "github.com/clintonveterinaryclinic/transcription-server/src/grpc/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/grpc/useradmin"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// saveLogs writes everything that is logged to a file instead. Call it before anything
// is logged, because the logger keeps the output it started with.
//
// # Returns
//
//   - func() string: Gets what was logged until now
func saveLogs(t *testing.T) func() string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = file
	t.Cleanup(func() {
		os.Stdout = stdout
		file.Close()
	})
	return func() string {
		saved, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(saved)
	}
}

// TestAPIKeys uses API keys through a real connection, with the interceptors
//
// # Parameters
//
//   - t:
func TestAPIKeys(t *testing.T) {
	logs := saveLogs(t)
	db := mongotest.NewDB(t)
	// The handlers use this one. Never the one from the environment.
	cfg := config.GetServerConfig()
	defer func(name string) { cfg.MongoDB = name }(cfg.MongoDB)
	cfg.MongoDB = db.Name()

	// Logged in with their username as the session token
	addUser := func(username string, privileges genuser.Privileges) user.DBUser {
		t.Helper()
		added := user.DBUser{UUID: uuid.New(), Username: username, State: genuser.State_ACTIVE, Privileges: &privileges, Sessions: []user.Session{
			{UUID: uuid.New(), HashedSessionToken: *util.QuickInsecureHash("token of " + username), Expiration: time.Now().Unix() + 120}}}
		if problems := repository.RegisterUser(t.Context(), db, added); problems != nil {
			t.Fatal(problems)
		}
		return added
	}
	neo := addUser("neo", genuser.Privileges_STAFF)
	addUser("admin", genuser.Privileges_ADMIN)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(
		grpc.ChainUnaryInterceptor(grpcimpl.UnaryInterceptors(db)...),
		grpc.ChainStreamInterceptor(grpcimpl.StreamInterceptors(db, 10)...),
	)
	tools := &grpcimpl.Tools{MongoClient: db.Client()}
	genapikey.RegisterApiKeyServiceServer(server, &Server{Tools: tools})
	genapikey.RegisterApiKeyAdminServer(server, &apikeyadmin.Server{Tools: tools})
	genauth.RegisterAuthServer(server, &auth.Server{Tools: tools})
	genroom.RegisterRoomServiceServer(server, &grpcroom.Server{Tools: tools})
	genuser.RegisterUserServiceServer(server, &grpcuser.Server{Tools: tools})
	genuser.RegisterUserAdminServer(server, &useradmin.Server{Tools: tools})
	go server.Serve(listener)
	defer server.Stop()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	keys, keyAdmin := genapikey.NewApiKeyServiceClient(conn), genapikey.NewApiKeyAdminClient(conn)
	sessions, rooms, users := genauth.NewAuthClient(conn), genroom.NewRoomServiceClient(conn), genuser.NewUserServiceClient(conn)
	userAdmin := genuser.NewUserAdminClient(conn)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	with := func(pairs ...string) context.Context { return metadata.AppendToOutgoingContext(ctx, pairs...) }
	neoSession, adminSession := with(grpcimpl.SessionTokenKey, "token of neo"), with(grpcimpl.SessionTokenKey, "token of admin")
	expect := func(name string, err error, want codes.Code) {
		t.Helper()
		if status.Code(err) != want {
			t.Errorf("%s: got %v, want %s", name, err, want)
		}
	}
	create := func(ctx context.Context) *genapikey.CreatedApiKey {
		t.Helper()
		response, err := keys.CreateApiKey(ctx, &genapikey.CreateApiKeyRequest{Name: "Exam 1 button", Expires: &genapikey.CreateApiKeyRequest_Expiration{Expiration: time.Now().Unix() + 100}})
		if err != nil || response.GetCreated().GetKey() == "" {
			t.Fatalf("unable to make an API key: %v, %v", response.GetProblems(), err)
		}
		return response.GetCreated()
	}
	neos, admins := create(neoSession), create(adminSession)
	id, neoKey, adminKey := neos.Details.Uuid, with(grpcimpl.APIKeyKey, neos.Key), with(grpcimpl.APIKeyKey, admins.Key)
	details := func(ctx context.Context) error {
		_, err := keys.GetThisApiKeyDetails(ctx, &genapikey.GetThisApiKeyDetailsRequest{})
		return err
	}

	// What it can do
	if got, err := keys.GetThisApiKeyDetails(neoKey, &genapikey.GetThisApiKeyDetailsRequest{}); err != nil || got.GetApiKey().GetUuid() != id || got.GetApiKey().GetOwnerUsername() != "neo" || got.GetSecondsLeft() < 60 {
		t.Errorf("details: got %v, %v", got, err)
	}
	if got, err := users.SearchForUser(neoKey, &genuser.SearchForUserRequest{Query: "x"}); err != nil {
		t.Errorf("a request of staff: got %v, %v", got, err)
	}

	// Only one, in the right header, and always the same answer
	wrong := neos.Key[:len(neos.Key)-1] + "~"
	for name, ctx := range map[string]context.Context{
		"nothing":               ctx,
		"both":                  metadata.AppendToOutgoingContext(neoSession, grpcimpl.APIKeyKey, neos.Key),
		"both, one is empty":    metadata.AppendToOutgoingContext(neoKey, grpcimpl.SessionTokenKey, ""),
		"both, one is wrong":    metadata.AppendToOutgoingContext(neoSession, grpcimpl.APIKeyKey, wrong),
		"the same one twice":    metadata.AppendToOutgoingContext(neoKey, grpcimpl.APIKeyKey, neos.Key),
		"two session tokens":    metadata.AppendToOutgoingContext(neoSession, grpcimpl.SessionTokenKey, "token of neo"),
		"wrong secret":          with(grpcimpl.APIKeyKey, wrong),
		"unknown":               with(grpcimpl.APIKeyKey, uuid.NewString()+neos.Key[36:]),
		"empty":                 with(grpcimpl.APIKeyKey, ""),
		"as a session token":    with(grpcimpl.SessionTokenKey, neos.Key),
		"session as an API key": with(grpcimpl.APIKeyKey, "token of neo"),
	} {
		_, unary := users.SearchForUser(ctx, &genuser.SearchForUserRequest{})
		stream, err := users.WatchMyDetails(ctx, &genuser.WatchMyDetailsRequest{})
		if err == nil {
			_, err = stream.Recv()
		}
		for _, err := range []error{unary, err} {
			if status.Code(err) != codes.Unauthenticated || status.Convert(err).Message() != "Not logged in" {
				t.Errorf("%s: got %v", name, err)
			}
		}
	}

	// What needs a session, or an API key
	never := &genapikey.CreateApiKeyRequest_Never{Never: true}
	for name, key := range map[string]context.Context{"neo": neoKey, "admin": adminKey} {
		_, err := keys.CreateApiKey(key, &genapikey.CreateApiKeyRequest{Name: "Another", Expires: never})
		expect(name+" makes one with an API key", err, codes.PermissionDenied)
		_, err = keys.ResumeApiKey(key, &genapikey.ResumeApiKeyRequest{ApiKeyUuid: id})
		expect(name+" resumes one with an API key", err, codes.PermissionDenied)
		_, err = keyAdmin.ResumeApiKey(key, &genapikey.ResumeApiKeyRequest{ApiKeyUuid: id})
		expect(name+" resumes anyone's with an API key", err, codes.PermissionDenied)
		_, err = sessions.GetThisSession(key, &genauth.GetThisSessionRequest{})
		expect(name+" gets a session with an API key", err, codes.PermissionDenied)
		_, err = sessions.LogoutEverywhere(key, &genauth.LogoutEverywhereRequest{})
		expect(name+" logs out with an API key", err, codes.PermissionDenied)
		_, err = userAdmin.RegisterUser(key, &genuser.RegisterUserRequest{Username: "morpheus"})
		expect(name+" adds a user with an API key", err, codes.PermissionDenied)
		_, err = userAdmin.ChangeUserPassword(key, &genuser.ChangeUserPasswordRequest{UserUuid: neos.Details.OwnerUuid, Password: "password"})
		expect(name+" changes a password with an API key", err, codes.PermissionDenied)
	}
	expect("details with a session", details(neoSession), codes.PermissionDenied)

	// Someone else's, and only admins can touch those
	notFound, err := keys.PauseApiKey(neoKey, &genapikey.PauseApiKeyRequest{ApiKeyUuid: admins.Details.Uuid})
	if problems := notFound.GetProblems().GetProblems(); err != nil || len(problems) != 1 || problems[0].GetProblemType() != genutil.ProblemType_NOT_FOUND || problems[0].GetField() != genutil.Field_API_KEY_UUID {
		t.Errorf("someone else's: got %v, %v", notFound, err)
	}
	for name, ctx := range map[string]context.Context{"session": neoSession, "API key": neoKey} {
		_, err := keyAdmin.PauseApiKey(ctx, &genapikey.PauseApiKeyRequest{ApiKeyUuid: admins.Details.Uuid})
		expect("pause as staff with "+name, err, codes.PermissionDenied)
		_, err = keyAdmin.DeleteAllApiKeys(ctx, &genapikey.DeleteAllApiKeysRequest{})
		expect("delete all as staff with "+name, err, codes.PermissionDenied)
		all, err := keyAdmin.WatchApiKeys(ctx, &genapikey.WatchApiKeysRequest{})
		if err == nil {
			_, err = all.Recv()
		}
		expect("watch all as staff with "+name, err, codes.PermissionDenied)
	}
	all, err := keyAdmin.WatchApiKeys(adminKey, &genapikey.WatchApiKeysRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := all.Recv(); err != nil || len(got.ApiKeys) != 2 || got.ApiKeys[0].OwnerUsername != "admin" || got.ApiKeys[1].Uuid != id {
		t.Errorf("all: got %v, %v", got, err)
	}

	// Pausing also ends the streams, and it's the same key after resuming
	watching, err := rooms.WatchRooms(neoKey, &genroom.WatchRoomsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := watching.Recv(); err != nil {
		t.Fatal(err)
	}
	if paused, err := keyAdmin.PauseApiKey(adminKey, &genapikey.PauseApiKeyRequest{ApiKeyUuid: id}); err != nil || paused.GetApiKey().GetState() != genapikey.ApiKeyState_PAUSED {
		t.Errorf("pause: got %v, %v", paused, err)
	}
	_, err = watching.Recv()
	expect("stream of a paused one", err, codes.Unauthenticated)
	expect("paused", details(neoKey), codes.Unauthenticated)
	if resumed, err := keys.ResumeApiKey(neoSession, &genapikey.ResumeApiKeyRequest{ApiKeyUuid: id}); err != nil || resumed.GetApiKey().GetState() != genapikey.ApiKeyState_ACTIVE {
		t.Errorf("resume: got %v, %v", resumed, err)
	}
	expect("resumed", details(neoKey), codes.OK)

	// The privileges and state of the owner count right away
	if _, problem := repository.UpdateUserPrivileges(ctx, db, neo.UUID, genuser.Privileges_GUEST); problem != nil {
		t.Fatal(problem)
	}
	_, err = users.SearchForUser(neoKey, &genuser.SearchForUserRequest{})
	expect("lower privileges", err, codes.PermissionDenied)
	expect("still works for the rest", details(neoKey), codes.OK)
	repository.UpdateUserState(ctx, db, neo.UUID, genuser.State_ACTIVE, genuser.State_DISABLED)
	expect("disabled owner", details(neoKey), codes.Unauthenticated)
	repository.UpdateUserState(ctx, db, neo.UUID, genuser.State_DISABLED, genuser.State_ACTIVE)
	expect("active again", details(neoKey), codes.OK)

	// It can delete itself
	if deleted, err := keys.DeleteApiKey(neoKey, &genapikey.DeleteApiKeyRequest{ApiKeyUuid: id}); err != nil || deleted.Problem != nil {
		t.Errorf("delete: got %v, %v", deleted, err)
	}
	expect("deleted", details(neoKey), codes.Unauthenticated)
	if deleted, err := keyAdmin.DeleteAllApiKeys(adminKey, &genapikey.DeleteAllApiKeysRequest{}); err != nil || deleted.Problem != nil {
		t.Errorf("delete all: got %v, %v", deleted, err)
	}
	expect("all deleted", details(adminKey), codes.Unauthenticated)
	for err = nil; err == nil; {
		_, err = all.Recv()
	}
	expect("stream of a deleted one", err, codes.Unauthenticated)
	if _, err := sessions.GetThisSession(adminSession, &genauth.GetThisSessionRequest{}); err != nil {
		t.Errorf("the session was ended too: %v", err)
	}

	saved := logs()
	for _, secret := range []string{neos.Key[36:], admins.Key[36:], wrong[36:], "token of"} {
		if strings.Contains(saved, secret) {
			t.Error("a key or session token is in the logs")
		}
	}
	if want := "GetThisApiKeyDetails from neo with API key " + id; !strings.Contains(saved, want) {
		t.Errorf("%q isn't in the logs", want)
	}
	if !strings.Contains(saved, "deleted all the API keys of everyone") {
		t.Error("it isn't in the logs that everything was deleted")
	}
}
