package user

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the UserService service
type Server struct {
	genuser.UnimplementedUserServiceServer
	Tools *grpcimpl.Tools
}

// WatchMyDetails streams the details of the user who made the request. The stream
// ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchMyDetails(req *genuser.WatchMyDetailsRequest, stream grpc.ServerStreamingServer[genuser.WatchMyDetailsResponse]) error {
	log.Debug("Received WatchMyDetails request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchMyDetails(stream.Context(), db, info.User, info.HashedSessionToken, stream.Send)
}

// UpdateMyDetails changes the details of the user who made the request
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.UpdateMyDetailsResponse:
//   - error:
func (s *Server) UpdateMyDetails(ctx context.Context, req *genuser.UpdateMyDetailsRequest) (*genuser.UpdateMyDetailsResponse, error) {
	log.Debug("Received UpdateMyDetails request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcUpdateMyDetails(ctx, db, grpcimpl.GetAuthInfo(ctx).User.UUID, req), nil
}

// SearchForUser finds the users that match a query
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.SearchForUserResponse:
//   - error:
func (s *Server) SearchForUser(ctx context.Context, req *genuser.SearchForUserRequest) (*genuser.SearchForUserResponse, error) {
	log.Debug("Received SearchForUser request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcSearchForUser(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
}
