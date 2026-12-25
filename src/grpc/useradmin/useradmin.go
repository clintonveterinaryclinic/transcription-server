package useradmin

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
)

// Server implements the UserAdmin service. The admin interceptor makes sure that
// only admins can use it.
type Server struct {
	genuser.UnimplementedUserAdminServer
	Tools *grpcimpl.Tools
}

// SearchForUser finds the users in any state that match a query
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
	log.Debug("Received admin SearchForUser request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcSearchForUser(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
}

// RegisterUser adds a new user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.RegisterUserResponse:
//   - error:
func (s *Server) RegisterUser(ctx context.Context, req *genuser.RegisterUserRequest) (*genuser.RegisterUserResponse, error) {
	log.Debug("Received admin RegisterUser request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcRegisterUser(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// UpdateUser changes the details of a user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.UpdateUserResponse:
//   - error:
func (s *Server) UpdateUser(ctx context.Context, req *genuser.UpdateUserRequest) (*genuser.UpdateUserResponse, error) {
	log.Debug("Received admin UpdateUser request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcUpdateUser(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// ChangeUserPassword changes the password of a user and logs them out everywhere
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.ChangeUserPasswordResponse:
//   - error:
func (s *Server) ChangeUserPassword(ctx context.Context, req *genuser.ChangeUserPasswordRequest) (*genuser.ChangeUserPasswordResponse, error) {
	log.Debug("Received admin ChangeUserPassword request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcChangeUserPassword(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// ResetPasswordAttempts unlocks a user who used the wrong password too many times
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.ResetPasswordAttemptsResponse:
//   - error:
func (s *Server) ResetPasswordAttempts(ctx context.Context, req *genuser.ResetPasswordAttemptsRequest) (*genuser.ResetPasswordAttemptsResponse, error) {
	log.Debug("Received admin ResetPasswordAttempts request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcResetPasswordAttempts(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// UpdateUserState approves, disables, or deletes a user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.UpdateUserStateResponse:
//   - error:
func (s *Server) UpdateUserState(ctx context.Context, req *genuser.UpdateUserStateRequest) (*genuser.UpdateUserStateResponse, error) {
	log.Debug("Received admin UpdateUserState request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcUpdateUserState(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// UpdateUserPermissions changes the privileges of a user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genuser.UpdateUserPermissionsResponse:
//   - error:
func (s *Server) UpdateUserPermissions(ctx context.Context, req *genuser.UpdateUserPermissionsRequest) (*genuser.UpdateUserPermissionsResponse, error) {
	log.Debug("Received admin UpdateUserPermissions request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcUpdateUserPermissions(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}
