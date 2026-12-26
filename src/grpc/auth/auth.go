package auth

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Server implements the Auth service
type Server struct {
	genauth.UnimplementedAuthServer
	Tools *grpcimpl.Tools
}

// WatchSessions streams your active sessions. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchSessions(req *genauth.GetSessionsRequest, stream grpc.ServerStreamingServer[genauth.GetSessionsResponse]) error {
	log.Debug("Received WatchSessions request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchSessions(stream.Context(), db, info.User, info.Credential, stream.Send)
}

// GetThisSession gets details about this session
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.GetThisSessionResponse:
//   - error:
func (s *Server) GetThisSession(ctx context.Context, req *genauth.GetThisSessionRequest) (*genauth.GetThisSessionResponse, error) {
	log.Debug("Received GetThisSession request")

	info := grpcimpl.GetAuthInfo(ctx)
	response := service.SvcGetThisSession(info.User, info.Credential.HashedSessionToken)
	if response == nil {
		// Shouldn't happen, the interceptor found the user by this session
		log.Error("User %s doesn't have the session they made a request with", info.User.UUID)
		return nil, status.Error(codes.Internal, "Unable to get this session")
	}
	return response, nil
}

// LogoutHere logs out of the session that made the request
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.LogoutHereResponse:
//   - error:
func (s *Server) LogoutHere(ctx context.Context, req *genauth.LogoutHereRequest) (*genauth.LogoutHereResponse, error) {
	log.Debug("Received LogoutHere request")

	info := grpcimpl.GetAuthInfo(ctx)
	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogoutHere(ctx, db, info.User.UUID, info.Credential.HashedSessionToken), nil
}

// LogoutSomewhere logs out of a specific session
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.LogoutSomewhereResponse:
//   - error:
func (s *Server) LogoutSomewhere(ctx context.Context, req *genauth.LogoutSomewhereRequest) (*genauth.LogoutSomewhereResponse, error) {
	log.Debug("Received LogoutSomewhere request")

	info := grpcimpl.GetAuthInfo(ctx)
	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogoutSomewhere(ctx, db, info.User.UUID, req), nil
}

// LogoutEverywhere logs out of all sessions
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.LogoutEverywhereResponse:
//   - error:
func (s *Server) LogoutEverywhere(ctx context.Context, req *genauth.LogoutEverywhereRequest) (*genauth.LogoutEverywhereResponse, error) {
	log.Debug("Received LogoutEverywhere request")

	info := grpcimpl.GetAuthInfo(ctx)
	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogoutEverywhere(ctx, db, info.User.UUID), nil
}
