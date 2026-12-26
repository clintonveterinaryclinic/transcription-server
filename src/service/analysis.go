package service

import (
	"context"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcStartAnalysis starts answering the questions of a tree from a transcription. The
// analyzer notices it in the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - recordings: Knows if all of the text is saved
//   - dbUser: The user who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *analysis.DBAnalysis: Nil if there were problems
//   - *genutil.ProblemList: Safe to send to the client. Nil if it was started.
func SvcStartAnalysis(ctx context.Context, db *mongo.Database, recordings *recorder.Recorder, dbUser *user.DBUser, req *genanalysis.StartAnalysisRequest) (*analysis.DBAnalysis, *genutil.ProblemList) {
	transcriptionUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetTranscriptionUuid())
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	asked, problems := findTree(ctx, db, req.GetTreeUuid())
	if problems != nil {
		return nil, problems
	}
	if len(asked.Questions) == 0 {
		return nil, util.ProblemToProblemList(&genutil.Problem{
			ProblemType: genutil.ProblemType_INVALID_INPUT, Message: "This question tree has no questions", Field: new(genutil.Field_TREE_UUID),
		})
	}
	if _, _, problem := findFinished(ctx, db, recordings, transcriptionUUID); problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}

	started := analysis.DBAnalysis{
		UUID: uuid.New(), UserUUID: dbUser.UUID, Username: dbUser.Username, TranscriptionUUID: transcriptionUUID,
		TreeUUID: asked.UUID, TreeName: asked.Name, Questions: asked.Questions,
		Created: time.Now().Unix(), State: genanalysis.AnalysisState_RUNNING, Turn: 1, Answers: map[string]analysis.Answer{},
	}
	if problem := repository.AddAnalysis(ctx, db, started); problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	log.Info("User %s started analysis %s of transcription %s", dbUser.Username, started.UUID, transcriptionUUID)
	return &started, nil
}

// SvcRetryAnalysis starts an analysis again after it failed. It can be anyone's.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Request from the client
//
// # Returns
//
//   - *analysis.DBAnalysis: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcRetryAnalysis(ctx context.Context, db *mongo.Database, req *genanalysis.RetryAnalysisRequest) (*analysis.DBAnalysis, *genutil.Problem) {
	analysisUUID, problem := parseUUID(genutil.Field_ANALYSIS_UUID, req.GetAnalysisUuid())
	if problem != nil {
		return nil, problem
	}
	return repository.RestartAnalysis(ctx, db, analysisUUID)
}

// SvcGetAnalyses gets the analyses of a transcription, without their questions.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Request from the client
//
// # Returns
//
//   - *genanalysis.GetAnalysesResponse: Never nil. Problems are safe to send to the client.
func SvcGetAnalyses(ctx context.Context, db *mongo.Database, req *genanalysis.GetAnalysesRequest) *genanalysis.GetAnalysesResponse {
	fail := func(problem *genutil.Problem) *genanalysis.GetAnalysesResponse {
		return &genanalysis.GetAnalysesResponse{Result: &genanalysis.GetAnalysesResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	transcriptionUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetTranscriptionUuid())
	if problem != nil {
		return fail(problem)
	}
	found, problem := repository.GetAnalyses(ctx, db, transcriptionUUID)
	if problem != nil {
		return fail(problem)
	}
	list := &genanalysis.AnalysisList{}
	for _, current := range found {
		list.Analyses = append(list.Analyses, current.ToProto())
	}
	return &genanalysis.GetAnalysesResponse{Result: &genanalysis.GetAnalysesResponse_Analyses{Analyses: list}}
}

// SvcWatchAnalysis sends an analysis, and sends it again every time there are new answers.
// Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - req: Request from the client
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchAnalysis(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, req *genanalysis.WatchAnalysisRequest, send func(*genanalysis.WatchAnalysisResponse) error) error {
	analysisUUID, problem := parseUUID(genutil.Field_ANALYSIS_UUID, req.GetAnalysisUuid())
	if problem != nil {
		return status.Error(codes.InvalidArgument, "The UUID of the analysis isn't valid")
	}
	return watchWhileLoggedIn(ctx, db, dbUser, hashedSessionToken, send, func(ctx context.Context, current *user.DBUser) (*genanalysis.WatchAnalysisResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_STAFF) {
			return nil, status.Error(codes.PermissionDenied, "Only staff, doctors, and admins can do this")
		}
		found, problem := repository.FindAnalysis(ctx, db, analysisUUID)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		if found == nil {
			return nil, status.Error(codes.NotFound, "Analysis not found")
		}
		return &genanalysis.WatchAnalysisResponse{Analysis: found.ToProto()}, nil
	}, analysis.Collection)
}
