package analysis

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"google.golang.org/grpc"
)

// Server implements the AnalysisService service. An interceptor makes sure that only staff
// and higher can use it, and that only doctors and higher can change answers.
type Server struct {
	genanalysis.UnimplementedAnalysisServiceServer
	Tools *grpcimpl.Tools
}

// StartAnalysis starts answering the questions of a tree
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genanalysis.StartAnalysisResponse:
//   - error:
func (s *Server) StartAnalysis(ctx context.Context, req *genanalysis.StartAnalysisRequest) (*genanalysis.StartAnalysisResponse, error) {
	log.Debug("Received StartAnalysis request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	started, problems := service.SvcStartAnalysis(ctx, db, s.Tools.Recorder, grpcimpl.GetAuthInfo(ctx).User, req)
	if problems != nil {
		return &genanalysis.StartAnalysisResponse{Result: &genanalysis.StartAnalysisResponse_Problems{Problems: problems}}, nil
	}
	return &genanalysis.StartAnalysisResponse{Result: &genanalysis.StartAnalysisResponse_Analysis{Analysis: started.ToProto()}}, nil
}

// RetryAnalysis starts an analysis again after it failed
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genanalysis.RetryAnalysisResponse:
//   - error:
func (s *Server) RetryAnalysis(ctx context.Context, req *genanalysis.RetryAnalysisRequest) (*genanalysis.RetryAnalysisResponse, error) {
	log.Debug("Received RetryAnalysis request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	started, problem := service.SvcRetryAnalysis(ctx, db, req)
	if problem != nil {
		return &genanalysis.RetryAnalysisResponse{Result: &genanalysis.RetryAnalysisResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genanalysis.RetryAnalysisResponse{Result: &genanalysis.RetryAnalysisResponse_Analysis{Analysis: started.ToProto()}}, nil
}

// CorrectAnswer saves the answer of a user instead of the one of the AI
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genanalysis.CorrectAnswerResponse:
//   - error:
func (s *Server) CorrectAnswer(ctx context.Context, req *genanalysis.CorrectAnswerRequest) (*genanalysis.CorrectAnswerResponse, error) {
	log.Debug("Received CorrectAnswer request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	changed, problem := service.SvcCorrectAnswer(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &genanalysis.CorrectAnswerResponse{Result: &genanalysis.CorrectAnswerResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genanalysis.CorrectAnswerResponse{Result: &genanalysis.CorrectAnswerResponse_Analysis{Analysis: changed.ToProto()}}, nil
}

// AnalyzeAgain answers everything again, except for what was corrected
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genanalysis.AnalyzeAgainResponse:
//   - error:
func (s *Server) AnalyzeAgain(ctx context.Context, req *genanalysis.AnalyzeAgainRequest) (*genanalysis.AnalyzeAgainResponse, error) {
	log.Debug("Received AnalyzeAgain request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	started, problem := service.SvcAnalyzeAgain(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &genanalysis.AnalyzeAgainResponse{Result: &genanalysis.AnalyzeAgainResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &genanalysis.AnalyzeAgainResponse{Result: &genanalysis.AnalyzeAgainResponse_Analysis{Analysis: started.ToProto()}}, nil
}

// GetAnalyses gets the analyses of a transcription
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genanalysis.GetAnalysesResponse:
//   - error:
func (s *Server) GetAnalyses(ctx context.Context, req *genanalysis.GetAnalysesRequest) (*genanalysis.GetAnalysesResponse, error) {
	log.Debug("Received GetAnalyses request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	return service.SvcGetAnalyses(ctx, db, req), nil
}

// WatchAnalysis sends an analysis every time there are new answers
//
// # Parameters
//
//   - req:
//   - stream:
//
// # Returns
//
//   - error:
func (s *Server) WatchAnalysis(req *genanalysis.WatchAnalysisRequest, stream grpc.ServerStreamingServer[genanalysis.WatchAnalysisResponse]) error {
	log.Debug("Received WatchAnalysis request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchAnalysis(stream.Context(), db, info.User, info.HashedSessionToken, req, stream.Send)
}
