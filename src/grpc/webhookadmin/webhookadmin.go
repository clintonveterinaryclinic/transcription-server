package webhookadmin

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the WebhookAdmin service. The admin interceptor makes sure
// that only admins can use it.
type Server struct {
	genwebhook.UnimplementedWebhookAdminServer
	Tools *grpcimpl.Tools
}

// WatchWebhooks streams every webhook. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchWebhooks(req *genwebhook.WatchWebhooksRequest, stream grpc.ServerStreamingServer[genwebhook.WatchWebhooksResponse]) error {
	log.Debug("Received WatchWebhooks request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchWebhooks(stream.Context(), db, info.User, info.HashedSessionToken, stream.Send)
}

// AddWebhook adds a new webhook
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genwebhook.AddWebhookResponse:
//   - error:
func (s *Server) AddWebhook(ctx context.Context, req *genwebhook.AddWebhookRequest) (*genwebhook.AddWebhookResponse, error) {
	log.Debug("Received AddWebhook request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcAddWebhook(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// EditWebhook changes a webhook
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genwebhook.EditWebhookResponse:
//   - error:
func (s *Server) EditWebhook(ctx context.Context, req *genwebhook.EditWebhookRequest) (*genwebhook.EditWebhookResponse, error) {
	log.Debug("Received EditWebhook request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcEditWebhook(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// DeleteWebhook deletes a webhook, and removes its
// microphones from their rooms
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genwebhook.DeleteWebhookResponse:
//   - error:
func (s *Server) DeleteWebhook(ctx context.Context, req *genwebhook.DeleteWebhookRequest) (*genwebhook.DeleteWebhookResponse, error) {
	log.Debug("Received DeleteWebhook request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcDeleteWebhook(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}
