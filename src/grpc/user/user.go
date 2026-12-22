package user

import (
	"context"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Server implements the UserService service
type Server struct {
	genuser.UnimplementedUserServiceServer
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
//   - *genuser.RegisterResponse:
//   - error:
func (s *Server) Register(ctx context.Context, req *genuser.RegisterRequest) (*genuser.RegisterResponse, error) {
	log.Debug("Received Register request")

	return nil, status.Error(codes.Unimplemented, "Register is not implemented yet")
}

// GetMyDetails
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.GetMyDetailsResponse:
//   - error:
func (s *Server) GetMyDetails(ctx context.Context, req *genuser.GetMyDetailsRequest) (*genuser.GetMyDetailsResponse, error) {
	log.Debug("Received GetMyDetails request")
	return nil, status.Error(codes.Unimplemented, "GetMyDetails is not implemented yet")
}
