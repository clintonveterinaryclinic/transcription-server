package noauth

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Server implements the NoAuth service. These requests are not authenticated.
type Server struct {
	gennoauth.UnimplementedNoAuthServer
	Tools *grpcimpl.Tools
}

// Register
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gennoauth.RegisterResponse:
//   - error:
func (s *Server) Register(ctx context.Context, req *gennoauth.RegisterRequest) (*gennoauth.RegisterResponse, error) {
	log.Debug("Received Register request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	problems := service.SvcRegisterUser(ctx, db, req)

	// Problems is empty if the user was registered
	return &gennoauth.RegisterResponse{Problems: problems.GetProblems()}, nil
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

	return nil, status.Error(codes.Unimplemented, "Login is not implemented yet")
}
