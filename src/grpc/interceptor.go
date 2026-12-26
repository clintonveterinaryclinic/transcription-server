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
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SessionTokenKey is the metadata key clients send their session token in
const SessionTokenKey = "x-session-token"

// APIKeyKey is the metadata key devices and programs send their API key in, instead of a
// session token
const APIKeyKey = "x-api-key"

// AuthInfo is who made a request, see GetAuthInfo
type AuthInfo struct {
	// The user who is logged in or who the API key belongs to, as they were when the
	// request started
	User *user.DBUser

	// The session or API key the request was made with
	Credential user.Credential
}

// describe is who made the request, for the logs
func (i *AuthInfo) describe() string {
	if i.Credential.IsAPIKey() {
		return i.User.Username + " with API key " + i.Credential.APIKeyUUID.String()
	}
	return i.User.Username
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
//   - *AuthInfo: Who made the request. Never nil in requests that need a session or API key, always nil in the ones that don't, see isPublic.
func GetAuthInfo(ctx context.Context) *AuthInfo {
	info, _ := ctx.Value(authInfoKey{}).(*AuthInfo)
	return info
}

// UnaryAuthInterceptor makes sure that normal requests have a valid session or API
// key.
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

// StreamAuthInterceptor makes sure that streams have a valid session or API key.
// Only checked when the stream starts, so streams have to end themselves when the
// session or API key does.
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

// isPublic is if a method can be called without a session or API key. Everything
// that isn't listed here needs one.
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

// authenticate checks the session token or API key of a request. Refuses requests with
// more than one, so it's always clear which one counts. The client gets the same message
// for everything that is wrong, and the reason is only in the logs.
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

	notLoggedIn := status.Error(codes.Unauthenticated, "Not logged in")
	tokens := metadata.ValueFromIncomingContext(ctx, SessionTokenKey)
	apiKeys := metadata.ValueFromIncomingContext(ctx, APIKeyKey)
	if len(tokens)+len(apiKeys) != 1 {
		// Only how many, never log what is in them
		log.Warn("Request to %s with %d session tokens and %d API keys, instead of one", fullMethod, len(tokens), len(apiKeys))
		return nil, notLoggedIn
	}

	var info AuthInfo
	var problem *genutil.Problem
	name := "session token"
	if len(apiKeys) == 1 {
		name = "API key"
		info.User, info.Credential, problem = service.GetUserFromAPIKey(ctx, db, apiKeys[0])
	} else {
		info.User, info.Credential, problem = service.GetUserFromSessionToken(ctx, db, tokens[0])
	}
	if problem != nil {
		// Not Unauthenticated, it may still be valid
		return nil, status.Error(codes.Unavailable, "Unable to check your "+name+". Try again later.")
	}
	if info.User == nil {
		log.Warn("Request to %s with an invalid %s", fullMethod, name)
		return nil, notLoggedIn
	}
	if info.Credential.IsAPIKey() {
		// What the handlers log only has the user
		log.Info("Request to %s from %s", fullMethod, info.describe())
	}
	return context.WithValue(ctx, authInfoKey{}, &info), nil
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
