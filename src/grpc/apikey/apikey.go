package apikey

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Server implements the ApiKeyService service, for managing your own API keys
type Server struct {
	genapikey.UnimplementedApiKeyServiceServer
	Tools *grpcimpl.Tools
}

// CreateApiKey makes an API key
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.CreateApiKeyResponse:
//   - error:
func (s *Server) CreateApiKey(ctx context.Context, req *genapikey.CreateApiKeyRequest) (*genapikey.CreateApiKeyResponse, error) {
	log.Debug("Received CreateApiKey request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcCreateAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// GetThisApiKeyDetails gets details about the API key this request is made with
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.GetThisApiKeyDetailsResponse:
//   - error:
func (s *Server) GetThisApiKeyDetails(ctx context.Context, req *genapikey.GetThisApiKeyDetailsRequest) (*genapikey.GetThisApiKeyDetailsResponse, error) {
	log.Debug("Received GetThisApiKeyDetails request")

	info := grpcimpl.GetAuthInfo(ctx)
	response := service.SvcGetThisAPIKeyDetails(info.User, info.Credential.APIKeyUUID)
	if response == nil {
		// Shouldn't happen, the interceptor found the user by this API key
		log.Error("User %s doesn't have the API key they made a request with", info.User.UUID)
		return nil, status.Error(codes.Internal, "Unable to get this API key")
	}
	return response, nil
}

// WatchApiKeys streams your API keys. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchApiKeys(req *genapikey.WatchApiKeysRequest, stream grpc.ServerStreamingServer[genapikey.WatchApiKeysResponse]) error {
	log.Debug("Received WatchApiKeys request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchAPIKeys(stream.Context(), db, info.User, info.Credential, service.OwnAPIKeys, stream.Send)
}

// PauseApiKey stops one of your API keys from working, until it's resumed
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.PauseApiKeyResponse:
//   - error:
func (s *Server) PauseApiKey(ctx context.Context, req *genapikey.PauseApiKeyRequest) (*genapikey.PauseApiKeyResponse, error) {
	log.Debug("Received PauseApiKey request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcPauseAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.OwnAPIKeys, req), nil
}

// PauseAllApiKeys pauses all of your API keys
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.PauseAllApiKeysResponse:
//   - error:
func (s *Server) PauseAllApiKeys(ctx context.Context, req *genapikey.PauseAllApiKeysRequest) (*genapikey.PauseAllApiKeysResponse, error) {
	log.Debug("Received PauseAllApiKeys request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcPauseAllAPIKeys(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.OwnAPIKeys), nil
}

// ResumeApiKey lets one of your API keys work again
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.ResumeApiKeyResponse:
//   - error:
func (s *Server) ResumeApiKey(ctx context.Context, req *genapikey.ResumeApiKeyRequest) (*genapikey.ResumeApiKeyResponse, error) {
	log.Debug("Received ResumeApiKey request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcResumeAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.OwnAPIKeys, req), nil
}

// DeleteApiKey deletes one of your API keys
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.DeleteApiKeyResponse:
//   - error:
func (s *Server) DeleteApiKey(ctx context.Context, req *genapikey.DeleteApiKeyRequest) (*genapikey.DeleteApiKeyResponse, error) {
	log.Debug("Received DeleteApiKey request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcDeleteAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.OwnAPIKeys, req), nil
}

// DeleteAllApiKeys deletes all of your API keys
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genapikey.DeleteAllApiKeysResponse:
//   - error:
func (s *Server) DeleteAllApiKeys(ctx context.Context, req *genapikey.DeleteAllApiKeysRequest) (*genapikey.DeleteAllApiKeysResponse, error) {
	log.Debug("Received DeleteAllApiKeys request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcDeleteAllAPIKeys(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.OwnAPIKeys), nil
}
