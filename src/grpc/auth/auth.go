package auth

import (
	"context"

	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Server implements the Auth service
type Server struct {
	genauth.UnimplementedAuthServer
	Tools *grpcimpl.Tools
}

// Login with your username and password
func (s *Server) Login(ctx context.Context, req *genauth.LoginRequest) (*genauth.LoginResponse, error) {
	log.Debug("Received Login request")
	return nil, status.Error(codes.Unimplemented, "Login is not implemented yet")
}

// WatchSessions streams your active sessions. The stream ends when this returns.
func (s *Server) WatchSessions(req *genauth.GetSessionsRequest, stream grpc.ServerStreamingServer[genauth.GetSessionsResponse]) error {
	log.Debug("Received WatchSessions request")
	return status.Error(codes.Unimplemented, "WatchSessions is not implemented yet")
}

// GetThisSession gets details about this session
func (s *Server) GetThisSession(ctx context.Context, req *genauth.GetThisSessionRequest) (*genauth.GetThisSessionResponse, error) {
	log.Debug("Received GetThisSession request")
	return nil, status.Error(codes.Unimplemented, "GetThisSession is not implemented yet")
}

// LogoutSomewhere logs out of a specific session
func (s *Server) LogoutSomewhere(ctx context.Context, req *genauth.LogoutSomewhereRequest) (*genauth.LogoutSomewhereResponse, error) {
	log.Debug("Received LogoutSomewhere request")
	return nil, status.Error(codes.Unimplemented, "LogoutSomewhere is not implemented yet")
}

// LogoutEverywhere logs out of all sessions
func (s *Server) LogoutEverywhere(ctx context.Context, req *genauth.LogoutEverywhereRequest) (*genauth.LogoutEverywhereResponse, error) {
	log.Debug("Received LogoutEverywhere request")
	return nil, status.Error(codes.Unimplemented, "LogoutEverywhere is not implemented yet")
}
