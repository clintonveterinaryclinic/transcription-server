package repository

import (
	"context"
	"errors"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// GetTrees gets the question trees of everyone, sorted by name and without their questions.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//
// # Returns
//
//   - []tree.DBTree: Empty if there are none
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func GetTrees(ctx context.Context, db *mongo.Database) ([]tree.DBTree, *genutil.Problem) {
	trees := []tree.DBTree{}
	cursor, err := db.Collection(tree.Collection).Find(ctx, bson.M{}, options.Find().
		SetProjection(bson.M{"questions": 0}).
		SetSort(bson.D{{Key: "name", Value: 1}, {Key: "_id", Value: 1}}).
		// So Exam 2 comes before Exam 10
		SetCollation(&options.Collation{Locale: "en", NumericOrdering: true}))
	if err == nil {
		err = cursor.All(ctx, &trees)
	}
	if err != nil {
		return nil, makeServerProblem("Unable to get the question trees", err)
	}
	return trees, nil
}

// FindTree gets a question tree.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - treeUUID:
//
// # Returns
//
//   - *tree.DBTree: Nil if there was a problem
//   - *genutil.Problem: Pointer to a potential problem that came up, also if it doesn't exist. Nil if there were no problems.
func FindTree(ctx context.Context, db *mongo.Database, treeUUID uuid.UUID) (*tree.DBTree, *genutil.Problem) {
	var found tree.DBTree
	err := db.Collection(tree.Collection).FindOne(ctx, bson.M{"_id": treeUUID}).Decode(&found)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, &genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Question tree not found",
			Field:       new(genutil.Field_TREE_UUID),
		}
	}
	if err != nil {
		return nil, makeServerProblem("Unable to look up the question tree", err)
	}
	return &found, nil
}

// AddTree inserts a new question tree exactly as given.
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
func AddTree(ctx context.Context, db *mongo.Database, added tree.DBTree) *genutil.Problem {
	if _, err := db.Collection(tree.Collection).InsertOne(ctx, added); err != nil {
		return makeServerProblem("Unable to save the question tree", err)
	}
	return nil
}

// EditTree changes the fields of a question tree that are set in the update.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - treeUUID:
//   - owner: It has to be their tree
//   - update: The fields to change. Not validated, see tree.Update.GetProblems.
//   - now: Unix timestamp in seconds
//
// # Returns
//
//   - *tree.DBTree: After the change. Nil if there was a problem.
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if there were no problems.
func EditTree(ctx context.Context, db *mongo.Database, treeUUID, owner uuid.UUID, update tree.Update, now int64) (*tree.DBTree, *genutil.Problem) {
	changes := bson.M{}
	if update.Name != nil {
		changes["name"] = *update.Name
	}
	if update.Description != nil {
		changes["description"] = update.Description
		if *update.Description == "" {
			changes["description"] = nil
		}
	}
	if update.Questions != nil {
		changes["questions"] = *update.Questions
		changes["question_count"] = tree.CountQuestions(*update.Questions)
	}

	if len(changes) > 0 {
		changes["updated"] = now
	}
	if update.IsFavorite != nil {
		changes["is_favorite"] = *update.IsFavorite
	}

	filter := bson.M{"_id": treeUUID, "owner_uuid": owner}
	var result *mongo.SingleResult
	if len(changes) == 0 {
		// Mongo doesn't allow an empty $set
		result = db.Collection(tree.Collection).FindOne(ctx, filter)
	} else {
		result = db.Collection(tree.Collection).FindOneAndUpdate(ctx, filter, bson.M{"$set": changes},
			options.FindOneAndUpdate().SetReturnDocument(options.After))
	}
	var updated tree.DBTree
	if err := result.Decode(&updated); errors.Is(err, mongo.ErrNoDocuments) {
		return nil, makeNotMyTreeProblem(ctx, db, treeUUID)
	} else if err != nil {
		return nil, makeServerProblem("Unable to change the question tree", err)
	}
	return &updated, nil
}

// DeleteTree removes a question tree from the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - treeUUID:
//   - owner: It has to be their tree
//
// # Returns
//
//   - *genutil.Problem: Pointer to a potential problem that came up. Nil if it was deleted.
func DeleteTree(ctx context.Context, db *mongo.Database, treeUUID, owner uuid.UUID) *genutil.Problem {
	result, err := db.Collection(tree.Collection).DeleteOne(ctx, bson.M{"_id": treeUUID, "owner_uuid": owner})
	if err != nil {
		return makeServerProblem("Unable to delete the question tree", err)
	}
	if result.DeletedCount == 0 {
		return makeNotMyTreeProblem(ctx, db, treeUUID)
	}
	return nil
}

// makeNotMyTreeProblem is why a user can't change a tree: it doesn't exist, or it's in the
// library of someone else
func makeNotMyTreeProblem(ctx context.Context, db *mongo.Database, treeUUID uuid.UUID) *genutil.Problem {
	if _, problem := FindTree(ctx, db, treeUUID); problem != nil {
		return problem
	}
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_UNAVAILABLE,
		Message:     "This question tree belongs to someone else. Copy it to change it.",
		Field:       new(genutil.Field_TREE_UUID),
	}
}
