package service

import (
	"context"
	"strings"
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

// SvcCorrectAnswer saves the answer of a user instead of the one of the AI. The analyzer
// notices it in the database if there are other questions to answer now.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *analysis.DBAnalysis: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcCorrectAnswer(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genanalysis.CorrectAnswerRequest) (*analysis.DBAnalysis, *genutil.Problem) {
	analysisUUID, problem := parseUUID(genutil.Field_ANALYSIS_UUID, req.GetAnalysisUuid())
	if problem != nil {
		return nil, problem
	}
	question := int(req.GetQuestion())
	changed, problem := repository.ChangeAnalysis(ctx, db, analysisUUID, func(current *analysis.DBAnalysis) (analysis.Change, *genutil.Problem) {
		questions := analysis.Flatten(current.Questions)
		if question < 0 || question >= len(questions) {
			return analysis.Change{}, makeInvalidFieldProblem(genutil.Field_QUESTION, "There is no such question")
		}
		if !current.Applying(questions)[question] {
			// Someone else may have just corrected the one it follows
			return analysis.Change{}, &genutil.Problem{
				ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This question doesn't apply anymore", Field: new(genutil.Field_QUESTION),
			}
		}
		answer, problem := makeCorrection(questions[question], req)
		if problem != nil {
			return analysis.Change{}, problem
		}
		answer.CorrectedBy = &dbUser.Username
		return current.Correct(question, answer), nil
	})
	if problem != nil {
		return nil, problem
	}
	log.Info("User %s corrected an answer of analysis %s", dbUser.Username, analysisUUID)
	return changed, nil
}

// makeCorrection makes the answer from a request, and checks that it fits the question
func makeCorrection(question analysis.Question, req *genanalysis.CorrectAnswerRequest) (analysis.Answer, *genutil.Problem) {
	invalid := func(message string) (analysis.Answer, *genutil.Problem) {
		return analysis.Answer{}, makeInvalidFieldProblem(genutil.Field_ANSWER, message)
	}
	switch result := req.GetResult().(type) {
	case *genanalysis.CorrectAnswerRequest_Option:
		if len(question.Options) == 0 {
			return invalid("This question doesn't have options")
		}
		if result.Option < 0 || int(result.Option) >= len(question.Options) {
			return invalid("There is no such option")
		}
		return analysis.Answer{Option: &result.Option}, nil
	case *genanalysis.CorrectAnswerRequest_Text:
		if len(question.Options) > 0 {
			return invalid("Pick one of the options")
		}
		text := strings.TrimSpace(result.Text)
		if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_TEXT, text, analysis.MaxAnswerLen, 1, true); problem != nil {
			return analysis.Answer{}, problem
		}
		return analysis.Answer{Text: &text}, nil
	case *genanalysis.CorrectAnswerRequest_NotMentioned:
		if result.NotMentioned {
			return analysis.Answer{}, nil
		}
	}
	return invalid("Required")
}

// SvcAnalyzeAgain answers everything again after an analysis is done, except for what was
// corrected. It can be anyone's.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *analysis.DBAnalysis: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcAnalyzeAgain(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genanalysis.AnalyzeAgainRequest) (*analysis.DBAnalysis, *genutil.Problem) {
	analysisUUID, problem := parseUUID(genutil.Field_ANALYSIS_UUID, req.GetAnalysisUuid())
	if problem != nil {
		return nil, problem
	}
	changed, problem := repository.ChangeAnalysis(ctx, db, analysisUUID, func(current *analysis.DBAnalysis) (analysis.Change, *genutil.Problem) {
		if current.State != genanalysis.AnalysisState_DONE {
			return analysis.Change{}, &genutil.Problem{
				ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This analysis isn't done", Field: new(genutil.Field_ANALYSIS_UUID),
			}
		}
		return current.AskAgain(), nil
	})
	if problem != nil {
		return nil, problem
	}
	log.Info("User %s started analysis %s again", dbUser.Username, analysisUUID)
	return changed, nil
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
