package transcription

import (
	"context"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"google.golang.org/grpc"
)

// Server implements the TranscriptionService service. An interceptor makes sure that
// only staff and higher can use it.
type Server struct {
	gentranscription.UnimplementedTranscriptionServiceServer
	Tools *grpcimpl.Tools
}

// StartRecording starts recording in a room
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentranscription.StartRecordingResponse:
//   - error:
func (s *Server) StartRecording(ctx context.Context, req *gentranscription.StartRecordingRequest) (*gentranscription.StartRecordingResponse, error) {
	log.Debug("Received StartRecording request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	started, problem := service.SvcStartRecording(ctx, db, grpcimpl.GetAuthInfo(ctx).User, req)
	if problem != nil {
		return &gentranscription.StartRecordingResponse{Result: &gentranscription.StartRecordingResponse_Problems{Problems: util.ProblemToProblemList(problem)}}, nil
	}
	return &gentranscription.StartRecordingResponse{Result: &gentranscription.StartRecordingResponse_Transcription{Transcription: started.ToProto()}}, nil
}

// PauseRecording stops listening until it's resumed
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentranscription.PauseRecordingResponse:
//   - error:
func (s *Server) PauseRecording(ctx context.Context, req *gentranscription.PauseRecordingRequest) (*gentranscription.PauseRecordingResponse, error) {
	log.Debug("Received PauseRecording request")

	changed, problems := s.change(ctx, req.GetTranscriptionUuid(), gentranscription.RecordingState_PAUSED)
	if problems != nil {
		return &gentranscription.PauseRecordingResponse{Result: &gentranscription.PauseRecordingResponse_Problems{Problems: problems}}, nil
	}
	return &gentranscription.PauseRecordingResponse{Result: &gentranscription.PauseRecordingResponse_Transcription{Transcription: changed}}, nil
}

// ResumeRecording goes on after a pause
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentranscription.ResumeRecordingResponse:
//   - error:
func (s *Server) ResumeRecording(ctx context.Context, req *gentranscription.ResumeRecordingRequest) (*gentranscription.ResumeRecordingResponse, error) {
	log.Debug("Received ResumeRecording request")

	changed, problems := s.change(ctx, req.GetTranscriptionUuid(), gentranscription.RecordingState_RECORDING)
	if problems != nil {
		return &gentranscription.ResumeRecordingResponse{Result: &gentranscription.ResumeRecordingResponse_Problems{Problems: problems}}, nil
	}
	return &gentranscription.ResumeRecordingResponse{Result: &gentranscription.ResumeRecordingResponse_Transcription{Transcription: changed}}, nil
}

// StopRecording ends a recording
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentranscription.StopRecordingResponse:
//   - error:
func (s *Server) StopRecording(ctx context.Context, req *gentranscription.StopRecordingRequest) (*gentranscription.StopRecordingResponse, error) {
	log.Debug("Received StopRecording request")

	changed, problems := s.change(ctx, req.GetTranscriptionUuid(), gentranscription.RecordingState_STOPPED)
	if problems != nil {
		return &gentranscription.StopRecordingResponse{Result: &gentranscription.StopRecordingResponse_Problems{Problems: problems}}, nil
	}
	return &gentranscription.StopRecordingResponse{Result: &gentranscription.StopRecordingResponse_Transcription{Transcription: changed}}, nil
}

func (s *Server) change(ctx context.Context, transcriptionUUID string, state gentranscription.RecordingState) (*gentranscription.Transcription, *genutil.ProblemList) {
	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	changed, problem := service.SvcChangeRecording(ctx, db, grpcimpl.GetAuthInfo(ctx).User, transcriptionUUID, state)
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	return changed.ToProto(), nil
}

// GetTranscriptions gets the transcriptions that were started last
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *gentranscription.GetTranscriptionsResponse:
//   - error:
func (s *Server) GetTranscriptions(ctx context.Context, req *gentranscription.GetTranscriptionsRequest) (*gentranscription.GetTranscriptionsResponse, error) {
	log.Debug("Received GetTranscriptions request")

	return service.SvcGetTranscriptions(ctx, s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB), req), nil
}

// WatchTranscription streams the text of a transcription. The stream ends when this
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
func (s *Server) WatchTranscription(req *gentranscription.WatchTranscriptionRequest, stream grpc.ServerStreamingServer[gentranscription.WatchTranscriptionResponse]) error {
	log.Debug("Received WatchTranscription request")

	db := s.Tools.MongoClient.Database(config.GetServerConfig().MongoDB)
	info := grpcimpl.GetAuthInfo(stream.Context())
	return service.SvcWatchTranscription(stream.Context(), db, s.Tools.Recorder, info.User, info.HashedSessionToken, req, stream.Send)
}
