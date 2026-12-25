package noauth

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
)

// Server implements the NoAuth service. These requests are not authenticated.
type Server struct {
	gennoauth.UnimplementedNoAuthServer
	Tools *grpcimpl.Tools
}

// Login with your username and password
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gennoauth.LoginResponse:
//   - error:
func (s *Server) Login(ctx context.Context, req *gennoauth.LoginRequest) (*gennoauth.LoginResponse, error) {
	log.Debug("Received Login request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcLogin(ctx, db, req), nil
}
