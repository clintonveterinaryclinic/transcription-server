package apikeyadmin

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the ApiKeyAdmin service, for managing the API keys of everyone. The
// admin interceptor makes sure that only admins can use it.
type Server struct {
	genapikey.UnimplementedApiKeyAdminServer
	Tools *grpcimpl.Tools
}

// WatchApiKeys streams the API keys of everyone. The stream ends when this returns.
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
	return service.SvcWatchAPIKeys(stream.Context(), db, info.User, info.Credential, service.EveryonesAPIKeys, stream.Send)
}

// PauseApiKey stops an API key of anyone from working, until it's resumed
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
	return service.SvcPauseAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.EveryonesAPIKeys, req), nil
}

// PauseAllApiKeys pauses the API keys of everyone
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
	return service.SvcPauseAllAPIKeys(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.EveryonesAPIKeys), nil
}

// ResumeApiKey lets an API key of anyone work again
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
	return service.SvcResumeAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.EveryonesAPIKeys, req), nil
}

// DeleteApiKey deletes an API key of anyone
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
	return service.SvcDeleteAPIKey(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.EveryonesAPIKeys, req), nil
}

// DeleteAllApiKeys deletes the API keys of everyone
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
	return service.SvcDeleteAllAPIKeys(ctx, db, grpcimpl.GetAuthInfo(ctx).User, service.EveryonesAPIKeys), nil
}
