package room

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the RoomService service. The admin interceptor makes sure that
// only admins can change rooms.
type Server struct {
	genroom.UnimplementedRoomServiceServer
	Tools *grpcimpl.Tools
}

// WatchRooms streams every room. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchRooms(req *genroom.WatchRoomsRequest, stream grpc.ServerStreamingServer[genroom.WatchRoomsResponse]) error {
	log.Debug("Received WatchRooms request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchRooms(stream.Context(), db, info.User, info.HashedSessionToken, stream.Send)
}

// AddRoom adds a new room
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genroom.AddRoomResponse:
//   - error:
func (s *Server) AddRoom(ctx context.Context, req *genroom.AddRoomRequest) (*genroom.AddRoomResponse, error) {
	log.Debug("Received AddRoom request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcAddRoom(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// EditRoom changes a room
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genroom.EditRoomResponse:
//   - error:
func (s *Server) EditRoom(ctx context.Context, req *genroom.EditRoomRequest) (*genroom.EditRoomResponse, error) {
	log.Debug("Received EditRoom request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcEditRoom(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// DeleteRoom deletes a room
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genroom.DeleteRoomResponse:
//   - error:
func (s *Server) DeleteRoom(ctx context.Context, req *genroom.DeleteRoomRequest) (*genroom.DeleteRoomResponse, error) {
	log.Debug("Received DeleteRoom request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcDeleteRoom(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}
