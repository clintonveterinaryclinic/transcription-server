package repository

import (
	"context"
	"errors"
	"iter"

	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// AddAnalysis inserts a new analysis exactly as given.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - added:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func AddAnalysis(ctx context.Context, db *mongo.Database, added analysis.DBAnalysis) *genutil.Problem {
	if _, err := db.Collection(analysis.Collection).InsertOne(ctx, added); err != nil {
		return makeServerProblem("Unable to start the analysis", err)
	}
	return nil
}

// GetAnalyses gets the analyses of a transcription, newest first. Without their questions
// and answers.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - transcriptionUUID:
//
// # Returns
//
//   - []analysis.DBAnalysis: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetAnalyses(ctx context.Context, db *mongo.Database, transcriptionUUID uuid.UUID) ([]analysis.DBAnalysis, *genutil.Problem) {
	return findAnalyses(ctx, db, bson.M{"transcription_uuid": transcriptionUUID},
		options.Find().SetSort(bson.D{{Key: "created", Value: -1}, {Key: "_id", Value: -1}}))
}

func findAnalyses(ctx context.Context, db *mongo.Database, filter bson.M, opts *options.FindOptionsBuilder) ([]analysis.DBAnalysis, *genutil.Problem) {
	found := []analysis.DBAnalysis{}
	cursor, err := db.Collection(analysis.Collection).Find(ctx, filter, opts.SetProjection(bson.M{"questions": 0, "answers": 0}))
	if err == nil {
		err = cursor.All(ctx, &found)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the analyses", err)
	}
	return found, nil
}

// FindAnalysis gets an analysis, with everything.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - analysisUUID:
//
// # Returns
//
//   - *analysis.DBAnalysis: Nil if it doesn't exist, or if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func FindAnalysis(ctx context.Context, db *mongo.Database, analysisUUID uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) {
	var found analysis.DBAnalysis
	err := db.Collection(analysis.Collection).FindOne(ctx, bson.M{"_id": analysisUUID}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, makeServerProblem("Unable to look up the analysis", err)
	}
	return &found, nil
}

// RestartAnalysis starts an analysis again. Only if it failed.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - analysisUUID:
//
// # Returns
//
//   - *analysis.DBAnalysis: After the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func RestartAnalysis(ctx context.Context, db *mongo.Database, analysisUUID uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) {
	var changed analysis.DBAnalysis
	err := db.Collection(analysis.Collection).FindOneAndUpdate(ctx,
		bson.M{"_id": analysisUUID, "state": genanalysis.AnalysisState_FAILED},
		bson.M{"$set": bson.M{"state": genanalysis.AnalysisState_RUNNING, "problem": nil}, "$inc": bson.M{"turn": 1}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&changed)
	if err == nil {
		return &changed, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeServerProblem("Unable to start the analysis again", err)
	}
	if _, problem := findExistingAnalysis(ctx, db, analysisUUID); problem != nil {
		return nil, problem
	}
	return nil, &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This analysis didn't fail", Field: new(genutil.Field_ANALYSIS_UUID)}
}

// findExistingAnalysis is FindAnalysis, with a problem if it doesn't exist
func findExistingAnalysis(ctx context.Context, db *mongo.Database, analysisUUID uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) {
	found, problem := FindAnalysis(ctx, db, analysisUUID)
	if problem == nil && found == nil {
		problem = &genutil.Problem{ProblemType: genutil.ProblemType_NOT_FOUND, Message: "Analysis not found", Field: new(genutil.Field_ANALYSIS_UUID)}
	}
	return found, problem
}

// ChangeAnalysis changes the answers of an analysis. If the AI is still answering, it has to
// start again with the new answers, and can't save the ones it was working on. After this
// it's RUNNING if there is a question left to answer, and DONE otherwise.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - analysisUUID:
//   - decide: Makes the change from the analysis as it is now. Called again if someone else changed it in the meantime. A problem stops it.
//
// # Returns
//
//   - *analysis.DBAnalysis: After the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func ChangeAnalysis(ctx context.Context, db *mongo.Database, analysisUUID uuid.UUID, decide func(*analysis.DBAnalysis) (analysis.Change, *genutil.Problem)) (*analysis.DBAnalysis, *genutil.Problem) {
	for {
		current, problem := findExistingAnalysis(ctx, db, analysisUUID)
		if problem != nil {
			return nil, problem
		}
		change, problem := decide(current)
		if problem != nil {
			return nil, problem
		}

		// Only these answers, so the ones that the AI saves right now aren't lost
		set, unset := bson.M{"problem": nil}, bson.M{}
		for _, question := range change.Remove {
			unset["answers."+analysis.AnswerKey(question)] = ""
			delete(current.Answers, analysis.AnswerKey(question))
		}
		for question, answer := range change.Set {
			set["answers."+analysis.AnswerKey(question)] = answer
			current.Answers[analysis.AnswerKey(question)] = answer
		}
		set["state"] = genanalysis.AnalysisState_RUNNING
		if current.IsComplete() {
			set["state"] = genanalysis.AnalysisState_DONE
		}

		var changed analysis.DBAnalysis
		err := db.Collection(analysis.Collection).FindOneAndUpdate(ctx,
			bson.M{"_id": analysisUUID, "turn": current.Turn},
			bson.M{"$set": set, "$unset": unset, "$inc": bson.M{"turn": 1}},
			options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&changed)
		if err == nil {
			return &changed, nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, makeServerProblem("Unable to change the analysis", err)
		}
	}
}

// AddAnswers saves answers of an analysis. Does nothing if it isn't running anymore.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - id:
//   - answers: By the index of the question. Replaces the ones that are there already.
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if they were saved.
func AddAnswers(ctx context.Context, db *mongo.Database, id jobs.ID, answers map[int]analysis.Answer) *genutil.Problem {
	set := bson.M{"problem": nil}
	for question, answer := range answers {
		set["answers."+analysis.AnswerKey(question)] = answer
	}
	return updateRunning(ctx, db, id, set, "Unable to save answers")
}

// FinishAnalysis is for when every question that applies has an answer.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - id:
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func FinishAnalysis(ctx context.Context, db *mongo.Database, id jobs.ID) *genutil.Problem {
	return updateRunning(ctx, db, id, bson.M{"state": genanalysis.AnalysisState_DONE, "problem": nil}, "Unable to finish an analysis")
}

// SetAnalysisProblem saves why an analysis isn't done yet.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - id:
//   - message: Safe to send to clients
//   - giveUp: If we stop trying, so the user can start it again
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was saved.
func SetAnalysisProblem(ctx context.Context, db *mongo.Database, id jobs.ID, message string, giveUp bool) *genutil.Problem {
	set := bson.M{"problem": message}
	if giveUp {
		set["state"] = genanalysis.AnalysisState_FAILED
	}
	return updateRunning(ctx, db, id, set, "Unable to save the problem of an analysis")
}

// updateRunning changes an analysis, only if it's still the same turn
func updateRunning(ctx context.Context, db *mongo.Database, id jobs.ID, set bson.M, message string) *genutil.Problem {
	_, err := db.Collection(analysis.Collection).UpdateOne(ctx,
		bson.M{"_id": id.UUID, "turn": id.Turn, "state": genanalysis.AnalysisState_RUNNING}, bson.M{"$set": set})
	if err != nil {
		return makeServerProblem(message, err)
	}
	return nil
}

// WatchRunningAnalyses gets every analysis that isn't done, and then all of them again every
// time that one is started or corrected, or its state changes. Use it with range, the same as WatchUser.
//
// # Parameters
//
//   - ctx: Cancel it to stop watching
//   - db: DB Client
//
// # Returns
//
//   - iter.Seq2[[]jobs.ID, *genutil.Problem]: If there is a problem, then it's the last thing you get.
func WatchRunningAnalyses(ctx context.Context, db *mongo.Database) iter.Seq2[[]jobs.ID, *genutil.Problem] {
	return watchStates(ctx, db, analysis.Collection, "Unable to watch the analyses", func() ([]jobs.ID, *genutil.Problem) {
		running, problem := findAnalyses(ctx, db, bson.M{"state": genanalysis.AnalysisState_RUNNING}, options.Find())
		ids := []jobs.ID{}
		for _, current := range running {
			ids = append(ids, jobs.ID{UUID: current.UUID, Turn: current.Turn})
		}
		return ids, problem
	})
}
