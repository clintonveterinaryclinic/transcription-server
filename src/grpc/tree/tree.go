package tree

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"
)

// Server implements the TreeService service. An interceptor makes sure that only doctors
// and higher can change something.
type Server struct {
	gentree.UnimplementedTreeServiceServer
	Tools *grpcimpl.Tools
}

// WatchTrees streams the question trees of everyone. The stream ends when this returns.
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchTrees(req *gentree.WatchTreesRequest, stream grpc.ServerStreamingServer[gentree.WatchTreesResponse]) error {
	log.Debug("Received WatchTrees request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchTrees(stream.Context(), db, info.User, info.HashedSessionToken, stream.Send)
}

// GetTree gets a question tree with its questions
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentree.GetTreeResponse:
//   - error:
func (s *Server) GetTree(ctx context.Context, req *gentree.GetTreeRequest) (*gentree.GetTreeResponse, error) {
	log.Debug("Received GetTree request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	result, problems := service.SvcGetTree(ctx, db, req)
	if problems != nil {
		return &gentree.GetTreeResponse{Result: &gentree.GetTreeResponse_Problems{Problems: problems}}, nil
	}
	return &gentree.GetTreeResponse{Result: &gentree.GetTreeResponse_Tree{Tree: result.ToProto(grpcimpl.GetAuthInfo(ctx).User.UUID)}}, nil
}

// AddTree adds a question tree to the library of the user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentree.AddTreeResponse:
//   - error:
func (s *Server) AddTree(ctx context.Context, req *gentree.AddTreeRequest) (*gentree.AddTreeResponse, error) {
	log.Debug("Received AddTree request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	result, problems := service.SvcAddTree(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problems != nil {
		return &gentree.AddTreeResponse{Result: &gentree.AddTreeResponse_Problems{Problems: problems}}, nil
	}
	return &gentree.AddTreeResponse{Result: &gentree.AddTreeResponse_Tree{Tree: result.ToProto(grpcimpl.GetAuthInfo(ctx).User.UUID)}}, nil
}

// CopyTree copies a question tree to the library of the user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentree.CopyTreeResponse:
//   - error:
func (s *Server) CopyTree(ctx context.Context, req *gentree.CopyTreeRequest) (*gentree.CopyTreeResponse, error) {
	log.Debug("Received CopyTree request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	result, problems := service.SvcCopyTree(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problems != nil {
		return &gentree.CopyTreeResponse{Result: &gentree.CopyTreeResponse_Problems{Problems: problems}}, nil
	}
	return &gentree.CopyTreeResponse{Result: &gentree.CopyTreeResponse_Tree{Tree: result.ToProto(grpcimpl.GetAuthInfo(ctx).User.UUID)}}, nil
}

// EditTree changes a question tree of the user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentree.EditTreeResponse:
//   - error:
func (s *Server) EditTree(ctx context.Context, req *gentree.EditTreeRequest) (*gentree.EditTreeResponse, error) {
	log.Debug("Received EditTree request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	result, problems := service.SvcEditTree(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problems != nil {
		return &gentree.EditTreeResponse{Result: &gentree.EditTreeResponse_Problems{Problems: problems}}, nil
	}
	return &gentree.EditTreeResponse{Result: &gentree.EditTreeResponse_Tree{Tree: result.ToProto(grpcimpl.GetAuthInfo(ctx).User.UUID)}}, nil
}

// DeleteTree deletes a question tree of the user
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentree.DeleteTreeResponse:
//   - error:
func (s *Server) DeleteTree(ctx context.Context, req *gentree.DeleteTreeRequest) (*gentree.DeleteTreeResponse, error) {
	log.Debug("Received DeleteTree request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return &gentree.DeleteTreeResponse{Problem: service.SvcDeleteTree(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)}, nil
}
