package grpc

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
)

// atLeast is these privileges and the ones that are higher
func atLeast(minimum genuser.Privileges) []genuser.Privileges {
	var all []genuser.Privileges
	for number := range genuser.Privileges_name {
		if privileges := genuser.Privileges(number); privileges >= minimum {
			all = append(all, privileges)
		}
	}
	return all
}

// access is who can call a method, and how
type access struct {
	// The lowest privileges that can call it
	privileges genuser.Privileges

	// If it can be called with a session token, and with an API key. Neither if it's public.
	session, apiKey bool
}

func sessionOrKey(minimum genuser.Privileges) access { return access{minimum, true, true} }
func onlySession(minimum genuser.Privileges) access  { return access{minimum, true, false} }
func onlyAPIKey(minimum genuser.Privileges) access   { return access{minimum, false, true} }

// Every method, and who can call it. Add new ones here, and to requirements if they need
// more than being logged in. Decide if a device should be able to do it with an API key.
var wantAccess = map[string]access{
	genutil.Version_GetVersion_FullMethodName: {},
	gennoauth.NoAuth_Login_FullMethodName:     {},

	genauth.Auth_WatchSessions_FullMethodName:    onlySession(genuser.Privileges_NONE),
	genauth.Auth_GetThisSession_FullMethodName:   onlySession(genuser.Privileges_NONE),
	genauth.Auth_LogoutHere_FullMethodName:       onlySession(genuser.Privileges_NONE),
	genauth.Auth_LogoutSomewhere_FullMethodName:  onlySession(genuser.Privileges_NONE),
	genauth.Auth_LogoutEverywhere_FullMethodName: onlySession(genuser.Privileges_NONE),

	genauth.SessionAdmin_WatchSessions_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),
	genauth.SessionAdmin_LogoutSession_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),
	genauth.SessionAdmin_LogoutUser_FullMethodName:    sessionOrKey(genuser.Privileges_ADMIN),

	genapikey.ApiKeyService_CreateApiKey_FullMethodName:         onlySession(genuser.Privileges_NONE),
	genapikey.ApiKeyService_GetThisApiKeyDetails_FullMethodName: onlyAPIKey(genuser.Privileges_NONE),
	genapikey.ApiKeyService_WatchApiKeys_FullMethodName:         sessionOrKey(genuser.Privileges_NONE),
	genapikey.ApiKeyService_PauseApiKey_FullMethodName:          sessionOrKey(genuser.Privileges_NONE),
	genapikey.ApiKeyService_PauseAllApiKeys_FullMethodName:      sessionOrKey(genuser.Privileges_NONE),
	genapikey.ApiKeyService_ResumeApiKey_FullMethodName:         onlySession(genuser.Privileges_NONE),
	genapikey.ApiKeyService_DeleteApiKey_FullMethodName:         sessionOrKey(genuser.Privileges_NONE),
	genapikey.ApiKeyService_DeleteAllApiKeys_FullMethodName:     sessionOrKey(genuser.Privileges_NONE),

	genapikey.ApiKeyAdmin_WatchApiKeys_FullMethodName:     sessionOrKey(genuser.Privileges_ADMIN),
	genapikey.ApiKeyAdmin_PauseApiKey_FullMethodName:      sessionOrKey(genuser.Privileges_ADMIN),
	genapikey.ApiKeyAdmin_PauseAllApiKeys_FullMethodName:  sessionOrKey(genuser.Privileges_ADMIN),
	genapikey.ApiKeyAdmin_ResumeApiKey_FullMethodName:     onlySession(genuser.Privileges_ADMIN),
	genapikey.ApiKeyAdmin_DeleteApiKey_FullMethodName:     sessionOrKey(genuser.Privileges_ADMIN),
	genapikey.ApiKeyAdmin_DeleteAllApiKeys_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),

	genuser.UserService_WatchMyDetails_FullMethodName:  sessionOrKey(genuser.Privileges_NONE),
	genuser.UserService_UpdateMyDetails_FullMethodName: sessionOrKey(genuser.Privileges_NONE),
	genuser.UserService_SearchForUser_FullMethodName:   sessionOrKey(genuser.Privileges_STAFF),

	genroom.RoomService_WatchRooms_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),
	genroom.RoomService_AddRoom_FullMethodName:    sessionOrKey(genuser.Privileges_ADMIN),
	genroom.RoomService_EditRoom_FullMethodName:   sessionOrKey(genuser.Privileges_ADMIN),
	genroom.RoomService_DeleteRoom_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),

	genwebhook.WebhookAdmin_WatchWebhooks_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_AddWebhook_FullMethodName:    sessionOrKey(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_EditWebhook_FullMethodName:   sessionOrKey(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_DeleteWebhook_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),

	gentranscription.TranscriptionService_StartRecording_FullMethodName:     sessionOrKey(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_PauseRecording_FullMethodName:     sessionOrKey(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_ResumeRecording_FullMethodName:    sessionOrKey(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_StopRecording_FullMethodName:      sessionOrKey(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_GetTranscriptions_FullMethodName:  sessionOrKey(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_WatchTranscription_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),

	genchat.ChatService_StartChat_FullMethodName:   sessionOrKey(genuser.Privileges_STAFF),
	genchat.ChatService_SendMessage_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),
	genchat.ChatService_RetryAnswer_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),
	genchat.ChatService_GetChats_FullMethodName:    sessionOrKey(genuser.Privileges_STAFF),
	genchat.ChatService_WatchChat_FullMethodName:   sessionOrKey(genuser.Privileges_STAFF),

	genanalysis.AnalysisService_StartAnalysis_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_RetryAnalysis_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_CorrectAnswer_FullMethodName: sessionOrKey(genuser.Privileges_DOCTOR),
	genanalysis.AnalysisService_AnalyzeAgain_FullMethodName:  sessionOrKey(genuser.Privileges_DOCTOR),
	genanalysis.AnalysisService_GetAnalyses_FullMethodName:   sessionOrKey(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_WatchAnalysis_FullMethodName: sessionOrKey(genuser.Privileges_STAFF),

	gentree.TreeService_WatchTrees_FullMethodName: sessionOrKey(genuser.Privileges_NONE),
	gentree.TreeService_GetTree_FullMethodName:    sessionOrKey(genuser.Privileges_NONE),
	gentree.TreeService_AddTree_FullMethodName:    sessionOrKey(genuser.Privileges_DOCTOR),
	gentree.TreeService_CopyTree_FullMethodName:   sessionOrKey(genuser.Privileges_DOCTOR),
	gentree.TreeService_EditTree_FullMethodName:   sessionOrKey(genuser.Privileges_DOCTOR),
	gentree.TreeService_DeleteTree_FullMethodName: sessionOrKey(genuser.Privileges_DOCTOR),

	genuser.UserAdmin_SearchForUser_FullMethodName:         sessionOrKey(genuser.Privileges_ADMIN),
	genuser.UserAdmin_RegisterUser_FullMethodName:          onlySession(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUser_FullMethodName:            sessionOrKey(genuser.Privileges_ADMIN),
	genuser.UserAdmin_ChangeUserPassword_FullMethodName:    onlySession(genuser.Privileges_ADMIN),
	genuser.UserAdmin_ResetPasswordAttempts_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUserState_FullMethodName:       sessionOrKey(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUserPermissions_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),

	genmicrophone.MicrophoneAdmin_WatchMicrophoneServers_FullMethodName:   sessionOrKey(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_AddMicrophoneServer_FullMethodName:      sessionOrKey(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_EditMicrophoneServer_FullMethodName:     sessionOrKey(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_DeleteMicrophoneServer_FullMethodName:   sessionOrKey(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_UpdateMicrophoneSettings_FullMethodName: sessionOrKey(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_StreamAudio_FullMethodName:              sessionOrKey(genuser.Privileges_ADMIN),
}

// A stream that only has a context
type fakeStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s fakeStream) Context() context.Context { return s.ctx }

// loggedInAs makes the context of a request from an active user, with a session token
func loggedInAs(ctx context.Context, privileges genuser.Privileges) context.Context {
	return requestWith(ctx, privileges, user.Credential{HashedSessionToken: "token"})
}

// requestWith makes the context of a request from an active user
func requestWith(ctx context.Context, privileges genuser.Privileges, credential user.Credential) context.Context {
	dbUser := &user.DBUser{Username: "neo", State: genuser.State_ACTIVE, Privileges: &privileges}
	return context.WithValue(ctx, authInfoKey{}, &AuthInfo{User: dbUser, Credential: credential})
}

// call runs the interceptors of a requirement, and checks that they agree and
// only call the handler if the request is allowed
func call(t *testing.T, r Requirement, ctx context.Context, method string) codes.Code {
	t.Helper()
	unaryCalled, streamCalled := false, false
	_, unaryErr := r.Unary()(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) {
		unaryCalled = true
		return nil, nil
	})
	streamErr := r.Stream()(nil, fakeStream{ctx: ctx}, &grpc.StreamServerInfo{FullMethod: method}, func(any, grpc.ServerStream) error {
		streamCalled = true
		return nil
	})
	if status.Code(unaryErr) != status.Code(streamErr) {
		t.Errorf("%s: unary got %v, stream got %v", method, unaryErr, streamErr)
	}
	if unaryCalled != (unaryErr == nil) || streamCalled != (streamErr == nil) {
		t.Errorf("%s: handler called: %v, %v, with errors %v, %v", method, unaryCalled, streamCalled, unaryErr, streamErr)
	}
	return status.Code(unaryErr)
}

// TestMethodPrivileges checks who can call every method in the protos, and if they can do
// it with an API key. Fails if one isn't in wantAccess, so new methods can't be left open by accident.
//
// # Parameters
//
//   - t:
func TestMethodPrivileges(t *testing.T) {
	var methods []string
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		// The ones in backend run on other servers, we are only their client
		if name := string(file.Package()); !strings.HasPrefix(name, "cvc.transcription.") || strings.HasPrefix(name, BackendPackages) {
			return true
		}
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				methods = append(methods, "/"+string(service.FullName())+"/"+string(service.Methods().Get(j).Name()))
			}
		}
		return true
	})
	slices.Sort(methods)
	if want := slices.Sorted(maps.Keys(wantAccess)); !slices.Equal(methods, want) {
		t.Fatalf("wantAccess has to have every method:\ngot  %v\nwant %v", want, methods)
	}

	credentials := map[string]user.Credential{"a session": {HashedSessionToken: "token"}, "an API key": {APIKeyUUID: uuid.New()}}
	for method, want := range wantAccess {
		public := !want.session && !want.apiKey
		if got := isPublic(method); got != public {
			t.Errorf("%s: public is %v", method, got)
		}
		for name, credential := range credentials {
			for _, privileges := range atLeast(genuser.Privileges_NONE) {
				allowed := true
				for _, requirement := range requirements {
					if code := call(t, requirement, requestWith(t.Context(), privileges, credential), method); code == codes.PermissionDenied {
						allowed = false
					} else if code != codes.OK {
						t.Errorf("%s as %s with %s: got %s", method, privileges, name, code)
					}
				}
				wantAllowed := public || privileges >= want.privileges &&
					(credential.IsSession() && want.session || credential.IsAPIKey() && want.apiKey)
				if allowed != wantAllowed {
					t.Errorf("%s as %s with %s: allowed is %v", method, privileges, name, allowed)
				}
			}
		}
	}

	// Everything in Auth is about the session, so new methods have to be refused by themselves
	withKey := requestWith(t.Context(), genuser.Privileges_ADMIN, credentials["an API key"])
	refused := slices.ContainsFunc(requirements, func(requirement Requirement) bool {
		return call(t, requirement, withKey, allOf(genauth.Auth_ServiceDesc)+"NewMethod") == codes.PermissionDenied
	})
	if !refused {
		t.Error("a new method of Auth can be called with an API key")
	}
}

// TestRequirements checks who each requirement lets through
//
// # Parameters
//
//   - t:
func TestRequirements(t *testing.T) {
	const method, other = "/test.Service/Method", "/test.Service/MethodTwo"
	only := func(privileges genuser.Privileges) []genuser.Privileges { return []genuser.Privileges{privileges} }
	for name, test := range map[string]struct {
		require func(...string) Requirement
		allowed []genuser.Privileges
	}{
		"staff":           {RequireStaff, only(genuser.Privileges_STAFF)},
		"doctor":          {RequireDoctor, only(genuser.Privileges_DOCTOR)},
		"admin":           {RequireAdmin, only(genuser.Privileges_ADMIN)},
		"at least guest":  {RequireAtLeastGuest, atLeast(genuser.Privileges_GUEST)},
		"at least staff":  {RequireAtLeastStaff, atLeast(genuser.Privileges_STAFF)},
		"at least doctor": {RequireAtLeastDoctor, atLeast(genuser.Privileges_DOCTOR)},
		"at least admin":  {RequireAtLeastAdmin, atLeast(genuser.Privileges_ADMIN)},
	} {
		t.Run(name, func(t *testing.T) {
			requirement := test.require(method)
			for _, privileges := range atLeast(genuser.Privileges_NONE) {
				want := codes.PermissionDenied
				if slices.Contains(test.allowed, privileges) {
					want = codes.OK
				}
				if got := call(t, requirement, loggedInAs(t.Context(), privileges), method); got != want {
					t.Errorf("%s: got %s, want %s", privileges, got, want)
				}
			}

			// Only the whole name counts, unless it's a service
			none := loggedInAs(t.Context(), genuser.Privileges_NONE)
			if got := call(t, requirement, none, other); got != codes.OK {
				t.Errorf("another method: got %s", got)
			}
			if got := call(t, test.require("/test.Service/"), none, other); got != codes.PermissionDenied {
				t.Errorf("whole service: got %s", got)
			}

			// Users who haven't been given any, and requests without a user
			noPrivileges := context.WithValue(t.Context(), authInfoKey{}, &AuthInfo{User: &user.DBUser{State: genuser.State_ACTIVE}})
			if got := call(t, requirement, noPrivileges, method); got != codes.PermissionDenied {
				t.Errorf("nil privileges: got %s", got)
			}
			if got := call(t, requirement, t.Context(), method); got != codes.Unauthenticated {
				t.Errorf("not logged in: got %s", got)
			}
		})
	}
}
