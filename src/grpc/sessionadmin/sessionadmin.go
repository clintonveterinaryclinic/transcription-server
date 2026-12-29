package sessionadmin

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the SessionAdmin service, for managing the sessions of everyone. The
// admin interceptor makes sure that only admins can use it.
type Server struct {
	genauth.UnimplementedSessionAdminServer
	Tools *grpcimpl.Tools
}

// WatchSessions streams the active sessions of everyone. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchSessions(req *genauth.WatchAllSessionsRequest, stream grpc.ServerStreamingServer[genauth.WatchAllSessionsResponse]) error {
	log.Debug("Received WatchSessions request for everyone")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchAllSessions(stream.Context(), db, info.User, info.Credential, stream.Send)
}

// LogoutSession ends one session of anyone
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.LogoutSessionResponse:
//   - error:
func (s *Server) LogoutSession(ctx context.Context, req *genauth.LogoutSessionRequest) (*genauth.LogoutSessionResponse, error) {
	log.Debug("Received LogoutSession request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogoutSession(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// LogoutUser ends all sessions of a user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genauth.LogoutUserResponse:
//   - error:
func (s *Server) LogoutUser(ctx context.Context, req *genauth.LogoutUserRequest) (*genauth.LogoutUserResponse, error) {
	log.Debug("Received LogoutUser request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogoutUser(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}
