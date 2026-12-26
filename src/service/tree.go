package service

import (
	"context"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcWatchTrees sends the question trees of everyone without their questions, and sends
// them again every time one changes. Everyone who is logged in can see them. Blocks until
// the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchTrees(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*gentree.WatchTreesResponse) error) error {
	return watchWhileLoggedIn(ctx, db, dbUser, hashedSessionToken, send, func(ctx context.Context, viewer *user.DBUser) (*gentree.WatchTreesResponse, error) {
		trees, problem := repository.GetTrees(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		response := &gentree.WatchTreesResponse{}
		for _, current := range trees {
			response.Trees = append(response.Trees, current.ToProto(viewer.UUID))
		}
		return response, nil
	}, tree.Collection)
}

// SvcGetTree gets a question tree with its questions.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Request from the client
//
// # Returns
//
//   - *tree.DBTree: Nil if there was a problem
//   - *genutil.ProblemList: Safe to send to the client. Nil if there were no problems.
func SvcGetTree(ctx context.Context, db *mongo.Database, req *gentree.GetTreeRequest) (*tree.DBTree, *genutil.ProblemList) {
	return findTree(ctx, db, req.GetTreeUuid())
}

func findTree(ctx context.Context, db *mongo.Database, inTreeUUID string) (*tree.DBTree, *genutil.ProblemList) {
	treeUUID, problem := parseUUID(genutil.Field_TREE_UUID, inTreeUUID)
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	found, problem := repository.FindTree(ctx, db, treeUUID)
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	return found, nil
}

// SvcAddTree adds a question tree to the library of the user who made the request.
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
//   - *tree.DBTree: Nil if there were problems
//   - *genutil.ProblemList: Everything that is wrong, safe to send to the client. Nil if it was added.
func SvcAddTree(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *gentree.AddTreeRequest) (*tree.DBTree, *genutil.ProblemList) {
	update, problems := makeTreeUpdate(&req.Name, req.Description, &gentree.QuestionList{Questions: req.GetQuestions()})
	if problems != nil {
		return nil, problems
	}
	added := tree.DBTree{Name: *update.Name, Questions: *update.Questions}
	if update.Description != nil && *update.Description != "" {
		added.Description = update.Description
	}
	return addTree(ctx, db, dbUser, added)
}

// addTree saves a new tree in the library of a user
func addTree(ctx context.Context, db *mongo.Database, owner *user.DBUser, added tree.DBTree) (*tree.DBTree, *genutil.ProblemList) {
	added.UUID = uuid.New()
	added.OwnerUUID, added.OwnerUsername = owner.UUID, owner.Username
	added.Updated = time.Now().Unix()
	// The one it was copied from can be
	added.IsFavorite = false
	added.QuestionCount = tree.CountQuestions(added.Questions)
	if problem := repository.AddTree(ctx, db, added); problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	log.Info("User %s added question tree %s", owner.Username, added.UUID)
	return &added, nil
}

// SvcCopyTree copies a question tree of anyone to the library of the user who made the
// request.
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
//   - *tree.DBTree: The new one. Nil if there was a problem.
//   - *genutil.ProblemList: Safe to send to the client. Nil if it was copied.
func SvcCopyTree(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *gentree.CopyTreeRequest) (*tree.DBTree, *genutil.ProblemList) {
	original, problems := findTree(ctx, db, req.GetTreeUuid())
	if problems != nil {
		return nil, problems
	}
	return addTree(ctx, db, dbUser, *original)
}

// SvcEditTree changes a question tree of the user who made the request. Only changes the
// fields that are in the request.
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
//   - *tree.DBTree: After the change. Nil if there were problems.
//   - *genutil.ProblemList: Everything that is wrong, safe to send to the client. Nil if it was changed.
func SvcEditTree(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *gentree.EditTreeRequest) (*tree.DBTree, *genutil.ProblemList) {
	treeUUID, problem := parseUUID(genutil.Field_TREE_UUID, req.GetTreeUuid())
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	update, problems := makeTreeUpdate(req.Name, req.Description, req.Questions)
	if problems != nil {
		return nil, problems
	}
	update.IsFavorite = req.IsFavorite
	updated, problem := repository.EditTree(ctx, db, treeUUID, dbUser.UUID, update, time.Now().Unix())
	if problem != nil {
		return nil, util.ProblemToProblemList(problem)
	}
	return updated, nil
}

// makeTreeUpdate makes a valid update from the fields of a request. The ones that are nil
// stay the same.
func makeTreeUpdate(name, description *string, questions *gentree.QuestionList) (tree.Update, *genutil.ProblemList) {
	update := tree.Update{Name: trimOptional(name), Description: trimOptional(description)}
	if questions != nil {
		update.Questions = new(tree.QuestionsFromProto(questions.GetQuestions()))
	}
	if problems := update.GetProblems(config.GetServerConfig()); len(problems) > 0 {
		return tree.Update{}, &genutil.ProblemList{Problems: problems}
	}
	return update, nil
}

// SvcDeleteTree deletes a question tree of the user who made the request.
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
//   - *genutil.Problem: Safe to send to the client. Nil if it was deleted.
func SvcDeleteTree(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *gentree.DeleteTreeRequest) *genutil.Problem {
	treeUUID, problem := parseUUID(genutil.Field_TREE_UUID, req.GetTreeUuid())
	if problem != nil {
		return problem
	}
	if problem := repository.DeleteTree(ctx, db, treeUUID, dbUser.UUID); problem != nil {
		return problem
	}
	log.Info("User %s deleted question tree %s", dbUser.Username, treeUUID)
	return nil
}
