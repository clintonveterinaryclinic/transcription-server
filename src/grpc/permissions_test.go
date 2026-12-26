package grpc

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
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

// Every method, and the privileges that can call it. Nil if it doesn't need a
// session. Add new ones here, and to requirements if they need more than being
// logged in.
var wantPrivileges = map[string][]genuser.Privileges{
	genutil.Version_GetVersion_FullMethodName: nil,
	gennoauth.NoAuth_Login_FullMethodName:     nil,

	genauth.Auth_WatchSessions_FullMethodName:    atLeast(genuser.Privileges_NONE),
	genauth.Auth_GetThisSession_FullMethodName:   atLeast(genuser.Privileges_NONE),
	genauth.Auth_LogoutHere_FullMethodName:       atLeast(genuser.Privileges_NONE),
	genauth.Auth_LogoutSomewhere_FullMethodName:  atLeast(genuser.Privileges_NONE),
	genauth.Auth_LogoutEverywhere_FullMethodName: atLeast(genuser.Privileges_NONE),

	genuser.UserService_WatchMyDetails_FullMethodName:  atLeast(genuser.Privileges_NONE),
	genuser.UserService_UpdateMyDetails_FullMethodName: atLeast(genuser.Privileges_NONE),
	genuser.UserService_SearchForUser_FullMethodName:   atLeast(genuser.Privileges_STAFF),

	genroom.RoomService_WatchRooms_FullMethodName: atLeast(genuser.Privileges_STAFF),
	genroom.RoomService_AddRoom_FullMethodName:    atLeast(genuser.Privileges_ADMIN),
	genroom.RoomService_EditRoom_FullMethodName:   atLeast(genuser.Privileges_ADMIN),
	genroom.RoomService_DeleteRoom_FullMethodName: atLeast(genuser.Privileges_ADMIN),

	genwebhook.WebhookAdmin_WatchWebhooks_FullMethodName: atLeast(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_AddWebhook_FullMethodName:    atLeast(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_EditWebhook_FullMethodName:   atLeast(genuser.Privileges_ADMIN),
	genwebhook.WebhookAdmin_DeleteWebhook_FullMethodName: atLeast(genuser.Privileges_ADMIN),

	gentranscription.TranscriptionService_StartRecording_FullMethodName:     atLeast(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_PauseRecording_FullMethodName:     atLeast(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_ResumeRecording_FullMethodName:    atLeast(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_StopRecording_FullMethodName:      atLeast(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_GetTranscriptions_FullMethodName:  atLeast(genuser.Privileges_STAFF),
	gentranscription.TranscriptionService_WatchTranscription_FullMethodName: atLeast(genuser.Privileges_STAFF),

	genchat.ChatService_StartChat_FullMethodName:   atLeast(genuser.Privileges_STAFF),
	genchat.ChatService_SendMessage_FullMethodName: atLeast(genuser.Privileges_STAFF),
	genchat.ChatService_RetryAnswer_FullMethodName: atLeast(genuser.Privileges_STAFF),
	genchat.ChatService_GetChats_FullMethodName:    atLeast(genuser.Privileges_STAFF),
	genchat.ChatService_WatchChat_FullMethodName:   atLeast(genuser.Privileges_STAFF),

	genanalysis.AnalysisService_StartAnalysis_FullMethodName: atLeast(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_RetryAnalysis_FullMethodName: atLeast(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_CorrectAnswer_FullMethodName: atLeast(genuser.Privileges_DOCTOR),
	genanalysis.AnalysisService_AnalyzeAgain_FullMethodName:  atLeast(genuser.Privileges_DOCTOR),
	genanalysis.AnalysisService_GetAnalyses_FullMethodName:   atLeast(genuser.Privileges_STAFF),
	genanalysis.AnalysisService_WatchAnalysis_FullMethodName: atLeast(genuser.Privileges_STAFF),

	gentree.TreeService_WatchTrees_FullMethodName: atLeast(genuser.Privileges_NONE),
	gentree.TreeService_GetTree_FullMethodName:    atLeast(genuser.Privileges_NONE),
	gentree.TreeService_AddTree_FullMethodName:    atLeast(genuser.Privileges_DOCTOR),
	gentree.TreeService_CopyTree_FullMethodName:   atLeast(genuser.Privileges_DOCTOR),
	gentree.TreeService_EditTree_FullMethodName:   atLeast(genuser.Privileges_DOCTOR),
	gentree.TreeService_DeleteTree_FullMethodName: atLeast(genuser.Privileges_DOCTOR),

	genuser.UserAdmin_SearchForUser_FullMethodName:         atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_RegisterUser_FullMethodName:          atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUser_FullMethodName:            atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_ChangeUserPassword_FullMethodName:    atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_ResetPasswordAttempts_FullMethodName: atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUserState_FullMethodName:       atLeast(genuser.Privileges_ADMIN),
	genuser.UserAdmin_UpdateUserPermissions_FullMethodName: atLeast(genuser.Privileges_ADMIN),

	genmicrophone.MicrophoneAdmin_WatchMicrophoneServers_FullMethodName:   atLeast(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_AddMicrophoneServer_FullMethodName:      atLeast(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_EditMicrophoneServer_FullMethodName:     atLeast(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_DeleteMicrophoneServer_FullMethodName:   atLeast(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_UpdateMicrophoneSettings_FullMethodName: atLeast(genuser.Privileges_ADMIN),
	genmicrophone.MicrophoneAdmin_StreamAudio_FullMethodName:              atLeast(genuser.Privileges_ADMIN),
}

// A stream that only has a context
type fakeStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s fakeStream) Context() context.Context { return s.ctx }

// loggedInAs makes the context of a request from an active user
func loggedInAs(ctx context.Context, privileges genuser.Privileges) context.Context {
	dbUser := &user.DBUser{Username: "neo", State: genuser.State_ACTIVE, Privileges: &privileges}
	return context.WithValue(ctx, authInfoKey{}, &AuthInfo{User: dbUser})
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

// TestMethodPrivileges checks who can call every method in the protos. Fails if
// one isn't in wantPrivileges, so new methods can't be left open by accident.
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
	if want := slices.Sorted(maps.Keys(wantPrivileges)); !slices.Equal(methods, want) {
		t.Fatalf("wantPrivileges has to have every method:\ngot  %v\nwant %v", want, methods)
	}

	for method, want := range wantPrivileges {
		if got := isPublic(method); got != (want == nil) {
			t.Errorf("%s: public is %v", method, got)
		}
		if want == nil {
			want = atLeast(genuser.Privileges_NONE)
		}
		for _, privileges := range atLeast(genuser.Privileges_NONE) {
			allowed := true
			for _, requirement := range requirements {
				if code := call(t, requirement, loggedInAs(t.Context(), privileges), method); code == codes.PermissionDenied {
					allowed = false
				} else if code != codes.OK {
					t.Errorf("%s as %s: got %s", method, privileges, code)
				}
			}
			if allowed != slices.Contains(want, privileges) {
				t.Errorf("%s as %s: allowed is %v", method, privileges, allowed)
			}
		}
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
