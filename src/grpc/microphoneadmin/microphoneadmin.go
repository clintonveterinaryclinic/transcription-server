package microphoneadmin

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the MicrophoneAdmin service. The admin interceptor makes sure
// that only admins can use it.
type Server struct {
	genmicrophone.UnimplementedMicrophoneAdminServer
	Tools *grpcimpl.Tools
}

// WatchMicrophoneServers streams every microphone server. The stream ends when this
// returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchMicrophoneServers(req *genmicrophone.WatchMicrophoneServersRequest, stream grpc.ServerStreamingServer[genmicrophone.WatchMicrophoneServersResponse]) error {
	log.Debug("Received WatchMicrophoneServers request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchMicrophoneServers(stream.Context(), db, info.User, info.HashedSessionToken, stream.Send)
}

// AddMicrophoneServer adds a new microphone server
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genmicrophone.AddMicrophoneServerResponse:
//   - error:
func (s *Server) AddMicrophoneServer(ctx context.Context, req *genmicrophone.AddMicrophoneServerRequest) (*genmicrophone.AddMicrophoneServerResponse, error) {
	log.Debug("Received AddMicrophoneServer request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcAddMicrophoneServer(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// EditMicrophoneServer changes a microphone server
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genmicrophone.EditMicrophoneServerResponse:
//   - error:
func (s *Server) EditMicrophoneServer(ctx context.Context, req *genmicrophone.EditMicrophoneServerRequest) (*genmicrophone.EditMicrophoneServerResponse, error) {
	log.Debug("Received EditMicrophoneServer request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcEditMicrophoneServer(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// DeleteMicrophoneServer deletes a microphone server, and removes its
// microphones from their rooms
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genmicrophone.DeleteMicrophoneServerResponse:
//   - error:
func (s *Server) DeleteMicrophoneServer(ctx context.Context, req *genmicrophone.DeleteMicrophoneServerRequest) (*genmicrophone.DeleteMicrophoneServerResponse, error) {
	log.Debug("Received DeleteMicrophoneServer request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcDeleteMicrophoneServer(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// UpdateMicrophoneSettings changes the settings of a microphone
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genmicrophone.UpdateMicrophoneSettingsResponse:
//   - error:
func (s *Server) UpdateMicrophoneSettings(ctx context.Context, req *genmicrophone.UpdateMicrophoneSettingsRequest) (*genmicrophone.UpdateMicrophoneSettingsResponse, error) {
	log.Debug("Received UpdateMicrophoneSettings request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcUpdateMicrophoneSettings(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// StreamAudio streams the audio of a microphone. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) StreamAudio(req *genmicrophone.StreamAudioRequest, stream grpc.ServerStreamingServer[genmicrophone.StreamAudioResponse]) error {
	log.Debug("Received StreamAudio request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcStreamAudio(stream.Context(), db, info.User, info.HashedSessionToken, req, stream.Send)
}
