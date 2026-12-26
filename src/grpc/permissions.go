package grpc

import (
	"context"
	"slices"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
)

// BackendPackages is what the names of the services on our other servers, like the
// microphone servers, start with. We are only their client, so never register one.
const BackendPackages = "cvc.transcription.backend."

// Which methods need more than being logged in. If a method is in more than one,
// it needs all of them.
var requirements = []Requirement{
	RequireAtLeastAdmin(allOf(genuser.UserAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genmicrophone.MicrophoneAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genwebhook.WebhookAdmin_ServiceDesc)),
	RequireAtLeastAdmin(
		genroom.RoomService_AddRoom_FullMethodName,
		genroom.RoomService_EditRoom_FullMethodName,
		genroom.RoomService_DeleteRoom_FullMethodName,
	),
	RequireAtLeastStaff(allOf(gentranscription.TranscriptionService_ServiceDesc)),
	RequireAtLeastStaff(allOf(genchat.ChatService_ServiceDesc)),
	RequireAtLeastStaff(allOf(genanalysis.AnalysisService_ServiceDesc)),
	RequireAtLeastDoctor(
		genanalysis.AnalysisService_CorrectAnswer_FullMethodName,
		genanalysis.AnalysisService_AnalyzeAgain_FullMethodName,
	),
	RequireAtLeastDoctor(
		gentree.TreeService_AddTree_FullMethodName,
		gentree.TreeService_CopyTree_FullMethodName,
		gentree.TreeService_EditTree_FullMethodName,
		gentree.TreeService_DeleteTree_FullMethodName,
	),
	RequireAtLeastStaff(
		genuser.UserService_SearchForUser_FullMethodName,
		genroom.RoomService_WatchRooms_FullMethodName,
	),
}

// UnaryInterceptors gets everything that runs before a normal request, in order.
//
// # Parameters
//
//   - db: DB Client
//
// # Returns
//
//   - []grpc.UnaryServerInterceptor:
func UnaryInterceptors(db *mongo.Database) []grpc.UnaryServerInterceptor {
	// First, the others need the user from the session
	interceptors := []grpc.UnaryServerInterceptor{UnaryAuthInterceptor(db)}
	for _, requirement := range requirements {
		interceptors = append(interceptors, requirement.Unary())
	}
	return interceptors
}

// StreamInterceptors gets everything that runs before a stream starts, in order.
//
// # Parameters
//
//   - db: DB Client
//   - maxOpen: See StreamLimitInterceptor
//
// # Returns
//
//   - []grpc.StreamServerInterceptor:
func StreamInterceptors(db *mongo.Database, maxOpen int) []grpc.StreamServerInterceptor {
	// First, the others need the user from the session
	interceptors := []grpc.StreamServerInterceptor{StreamAuthInterceptor(db)}
	for _, requirement := range requirements {
		interceptors = append(interceptors, requirement.Stream())
	}
	return append(interceptors, StreamLimitInterceptor(maxOpen))
}

// Requirement is the privileges a user needs for some methods. Use its
// interceptors after the ones that check the session.
//
// RequireAtLeast follows the order of the privileges, so higher ones are allowed
// too. That's what most methods need. The ones without it only allow exactly
// those privileges, so RequireDoctor refuses admins.
type Requirement struct {
	privileges genuser.Privileges

	// If users with higher privileges are also allowed
	orHigher bool

	// Sent to users who don't have them
	message string

	// Full names, or a prefix that ends with / for a whole service
	methods []string
}

// RequireStaff makes methods only available to STAFF, not to anyone higher.
//
// # Parameters
//
//   - methods: Full names like genuser.UserService_SearchForUser_FullMethodName, or a whole service with allOf
//
// # Returns
//
//   - Requirement:
func RequireStaff(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_STAFF, orHigher: false, message: "Only staff can do this", methods: methods}
}

// RequireDoctor makes methods only available to DOCTOR, not to anyone higher.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireDoctor(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_DOCTOR, orHigher: false, message: "Only doctors can do this", methods: methods}
}

// RequireAdmin makes methods only available to ADMIN.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireAdmin(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_ADMIN, orHigher: false, message: "Only admins can do this", methods: methods}
}

// RequireAtLeastGuest makes methods available to GUEST, STAFF, DOCTOR, and ADMIN.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireAtLeastGuest(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_GUEST, orHigher: true, message: "Only guests, staff, doctors, and admins can do this", methods: methods}
}

// RequireAtLeastStaff makes methods available to STAFF, DOCTOR, and ADMIN.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireAtLeastStaff(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_STAFF, orHigher: true, message: "Only staff, doctors, and admins can do this", methods: methods}
}

// RequireAtLeastDoctor makes methods available to DOCTOR and ADMIN.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireAtLeastDoctor(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_DOCTOR, orHigher: true, message: "Only doctors and admins can do this", methods: methods}
}

// RequireAtLeastAdmin makes methods available to ADMIN. The same as RequireAdmin,
// for as long as nothing is higher.
//
// # Parameters
//
//   - methods: See RequireStaff
//
// # Returns
//
//   - Requirement:
func RequireAtLeastAdmin(methods ...string) Requirement {
	return Requirement{privileges: genuser.Privileges_ADMIN, orHigher: true, message: "Only admins can do this", methods: methods}
}

// allOf is every method of a service, including the ones that are added later
func allOf(service grpc.ServiceDesc) string {
	return "/" + service.ServiceName + "/"
}

// Unary checks the requirement for normal requests
func (r Requirement) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if err := r.check(ctx, info.FullMethod); err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// Stream checks the requirement when a stream starts. If the privileges are
// lowered later, the stream has to end itself.
func (r Requirement) Stream() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := r.check(stream.Context(), info.FullMethod); err != nil {
			return err
		}
		return handler(srv, stream)
	}
}

// check is if the user who made a request can call this method.
//
// # Parameters
//
//   - ctx: Context of the request, with the AuthInfo in it
//   - fullMethod: The method that is being called
//
// # Returns
//
//   - error: Safe to send to the client. Nil if the request is allowed.
func (r Requirement) check(ctx context.Context, fullMethod string) error {
	if !slices.ContainsFunc(r.methods, func(method string) bool {
		return method == fullMethod || strings.HasSuffix(method, "/") && strings.HasPrefix(fullMethod, method)
	}) {
		return nil
	}

	info := GetAuthInfo(ctx)
	if info == nil {
		return status.Error(codes.Unauthenticated, "Not logged in")
	}
	// HasPrivileges also checks that they are active, and have any at all
	if !info.User.HasPrivileges(r.privileges) || !r.orHigher && *info.User.Privileges != r.privileges {
		log.Warn("User %s isn't allowed to call %s", info.User.Username, fullMethod)
		return status.Error(codes.PermissionDenied, r.message)
	}
	return nil
}
