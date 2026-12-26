package chat

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"google.golang.org/grpc"
)

// Server implements the ChatService service. An interceptor makes sure that only staff
// and higher can use it.
type Server struct {
	genchat.UnimplementedChatServiceServer
	Tools *grpcimpl.Tools
}

// StartChat starts a chat about a transcription
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genchat.StartChatResponse:
//   - error:
func (s *Server) StartChat(ctx context.Context, req *genchat.StartChatRequest) (*genchat.StartChatResponse, error) {
	log.Debug("Received StartChat request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	changed, problem := service.SvcStartChat(ctx, db, s.Tools.Recorder, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &genchat.StartChatResponse{Result: &genchat.StartChatResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genchat.StartChatResponse{Result: &genchat.StartChatResponse_Chat{Chat: changed.ToProto()}}, nil
}

// SendMessage sends another message in a chat
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genchat.SendMessageResponse:
//   - error:
func (s *Server) SendMessage(ctx context.Context, req *genchat.SendMessageRequest) (*genchat.SendMessageResponse, error) {
	log.Debug("Received SendMessage request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	changed, problem := service.SvcSendMessage(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &genchat.SendMessageResponse{Result: &genchat.SendMessageResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genchat.SendMessageResponse{Result: &genchat.SendMessageResponse_Chat{Chat: changed.ToProto()}}, nil
}

// RetryAnswer asks for an answer again, after it didn't work
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genchat.RetryAnswerResponse:
//   - error:
func (s *Server) RetryAnswer(ctx context.Context, req *genchat.RetryAnswerRequest) (*genchat.RetryAnswerResponse, error) {
	log.Debug("Received RetryAnswer request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	changed, problem := service.SvcRetryAnswer(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &genchat.RetryAnswerResponse{Result: &genchat.RetryAnswerResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genchat.RetryAnswerResponse{Result: &genchat.RetryAnswerResponse_Chat{Chat: changed.ToProto()}}, nil
}

// GetChats gets the chats that changed last
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genchat.GetChatsResponse:
//   - error:
func (s *Server) GetChats(ctx context.Context, req *genchat.GetChatsRequest) (*genchat.GetChatsResponse, error) {
	log.Debug("Received GetChats request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcGetChats(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req), nil
}

// WatchChat streams a chat. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchChat(req *genchat.WatchChatRequest, stream grpc.ServerStreamingServer[genchat.WatchChatResponse]) error {
	log.Debug("Received WatchChat request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchChat(stream.Context(), db, s.Tools.Answerer, info.User, info.HashedSessionToken, req, stream.Send)
}
