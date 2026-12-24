package grpc

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SessionTokenKey is the metadata key clients send their session token in
const SessionTokenKey = "x-session-token"

// AuthInfo is who made a request, see GetAuthInfo
type AuthInfo struct {
	// The user who is logged in, as they were when the request started
	User *user.DBUser

	// Hash of the session token the request was made with
	HashedSessionToken string
}

// Key of the AuthInfo in the context. Its own type so nothing else can use the
// same key.
type authInfoKey struct{}

// GetAuthInfo gets who made this request.
//
// # Parameters
//
//   - ctx: Context of the request
//
// # Returns
//
//   - *AuthInfo: Who made the request. Never nil in requests that need a session, always nil in the ones that don't, see isPublic.
func GetAuthInfo(ctx context.Context) *AuthInfo {
	info, _ := ctx.Value(authInfoKey{}).(*AuthInfo)
	return info
}

// UnaryAuthInterceptor makes sure that normal requests have a valid session.
//
// # Parameters
//
//   - db: DB Client
//
// # Returns
//
//   - grpc.UnaryServerInterceptor:
func UnaryAuthInterceptor(db *mongo.Database) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, err := authenticate(ctx, db, info.FullMethod)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamAuthInterceptor makes sure that streams have a valid session. Only
// checked when the stream starts, so streams have to end themselves when the
// session does.
//
// # Parameters
//
//   - db: DB Client
//
// # Returns
//
//   - grpc.StreamServerInterceptor:
func StreamAuthInterceptor(db *mongo.Database) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, err := authenticate(stream.Context(), db, info.FullMethod)
		if err != nil {
			return err
		}
		return handler(srv, &authenticatedStream{ServerStream: stream, ctx: ctx})
	}
}

// A stream can't be given another context, so this replaces the one it returns
type authenticatedStream struct {
	grpc.ServerStream
	ctx context.Context
}

// Context of the stream, including the AuthInfo
func (s *authenticatedStream) Context() context.Context {
	return s.ctx
}

// isPublic is if a method can be called without a session. Everything that
// isn't listed here needs one.
//
// # Parameters
//
//   - fullMethod: Like /cvc.transcription.util.Version/GetVersion
//
// # Returns
//
//   - bool:
func isPublic(fullMethod string) bool {
	return fullMethod == genutil.Version_GetVersion_FullMethodName ||
		strings.HasPrefix(fullMethod, "/"+gennoauth.NoAuth_ServiceDesc.ServiceName+"/")
}

// authenticate checks the session token of a request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - fullMethod: The method that is being called
//
// # Returns
//
//   - context.Context: Context for the handler, with the AuthInfo in it. Unchanged if the method is public.
//   - error: Safe to send to the client. Nil if the request is allowed.
func authenticate(ctx context.Context, db *mongo.Database, fullMethod string) (context.Context, error) {
	if isPublic(fullMethod) {
		return ctx, nil
	}

	tokens := metadata.ValueFromIncomingContext(ctx, SessionTokenKey)
	if len(tokens) != 1 {
		log.Warn("Request to %s without a session token", fullMethod)
		return nil, status.Error(codes.Unauthenticated, "Not logged in")
	}

	dbUser, hashedToken, problem := service.GetUserFromSessionToken(ctx, db, tokens[0])
	if problem != nil {
		// Not Unauthenticated, the session may still be valid
		return nil, status.Error(codes.Unavailable, "Unable to check your session. Try again later.")
	}
	if dbUser == nil {
		log.Warn("Request to %s with an invalid session token", fullMethod)
		return nil, status.Error(codes.Unauthenticated, "Not logged in")
	}

	return context.WithValue(ctx, authInfoKey{}, &AuthInfo{User: dbUser, HashedSessionToken: hashedToken}), nil
}

// UnaryAdminInterceptor makes sure that only admins can use the UserAdmin
// service. Has to run after UnaryAuthInterceptor.
//
// # Returns
//
//   - grpc.UnaryServerInterceptor:
func UnaryAdminInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if err := checkAdmin(ctx, info.FullMethod); err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamAdminInterceptor does the same as UnaryAdminInterceptor, but for streams.
// Has to run after StreamAuthInterceptor.
//
// # Returns
//
//   - grpc.StreamServerInterceptor:
func StreamAdminInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := checkAdmin(stream.Context(), info.FullMethod); err != nil {
			return err
		}
		return handler(srv, stream)
	}
}

// checkAdmin checks that the user is an admin if the method needs it.
//
// # Parameters
//
//   - ctx: Context of the request, with the AuthInfo in it
//   - fullMethod: The method that is being called
//
// # Returns
//
//   - error: Safe to send to the client. Nil if the request is allowed.
func checkAdmin(ctx context.Context, fullMethod string) error {
	if !strings.HasPrefix(fullMethod, "/"+genuser.UserAdmin_ServiceDesc.ServiceName+"/") {
		return nil
	}

	info := GetAuthInfo(ctx)
	if info == nil {
		return status.Error(codes.Unauthenticated, "Not logged in")
	}
	if !info.User.HasPrivileges(genuser.Privileges_ADMIN) {
		log.Warn("User %s isn't an admin, so can't call %s", info.User.Username, fullMethod)
		return status.Error(codes.PermissionDenied, "Only admins can do this")
	}
	return nil
}

// StreamLimitInterceptor refuses new streams when too many are open. Put it after
// the other interceptors, so that only allowed requests are counted.
//
// # Parameters
//
//   - maxOpen: Max number of streams that can be open at once, from all users together
//
// # Returns
//
//   - grpc.StreamServerInterceptor:
func StreamLimitInterceptor(maxOpen int) grpc.StreamServerInterceptor {
	var open atomic.Int64
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		// Count it before checking, so streams that start together can't all fit
		defer open.Add(-1)
		if open.Add(1) > int64(maxOpen) {
			log.Warn("Refused %s, there are already %d streams open", info.FullMethod, maxOpen)
			return status.Error(codes.ResourceExhausted, "Too many open streams. Try again later.")
		}
		return handler(srv, stream)
	}
}
