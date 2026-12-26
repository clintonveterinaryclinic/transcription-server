package tree

import (
	"context"
	"fmt"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Collection is where question trees are stored
const Collection = "question_trees"

// The most questions in a tree, how many of them can follow each other, and the most
// options of a question. An exam doesn't need more, and Mongo only allows 100 levels in a
// document, where each of ours takes 4.
const (
	maxQuestions = 500
	maxLevels    = 10
	maxOptions   = 20
)

// Question is asked about an exam. With options, one of them is picked. Without, it's an
// open question.
type Question struct {
	Text string `bson:"text"`

	// Empty for an open question
	Options []Option `bson:"options"`

	// Only asked if it was not mentioned. Empty for an open question.
	NotMentioned []Question `bson:"not_mentioned"`
}

// Option is one of the possible answers
type Option struct {
	Text string `bson:"text"`

	// Only asked if this option is picked
	Questions []Question `bson:"questions"`
}

// DBTree is how question trees are represented in the database. All fields are mutable
// unless marked otherwise.
type DBTree struct {
	// Generated when it's added. Immutable
	UUID uuid.UUID `bson:"_id"`

	// The user whose library it's in. The username is copied, it's unique and never
	// changes. Immutable
	OwnerUUID     uuid.UUID `bson:"owner_uuid"`
	OwnerUsername string    `bson:"owner_username"`

	// Human readable. Not unique.
	Name string `bson:"name"`

	// Nil if there isn't one
	Description *string `bson:"description"`

	// Unix timestamp in seconds of the last change
	Updated int64 `bson:"updated"`

	// If the owner wants it to be first. Nobody else gets to see it.
	IsFavorite bool `bson:"is_favorite"`

	// With the ones that follow an option. Counted when it's saved, so the list of trees
	// doesn't need the questions.
	QuestionCount int `bson:"question_count"`

	// The ones that are always asked, in order
	Questions []Question `bson:"questions"`
}

// Update is a change to a tree. Fields that are nil are left as they are. Trim them first.
type Update struct {
	Name *string

	// Blank removes it
	Description *string

	Questions *[]Question

	// Doesn't count as a change of the tree itself
	IsFavorite *bool
}

// GetProblems checks the fields that will be changed. Empty if there are no problems.
func (u *Update) GetProblems(cfg *config.ServerConfig) []*genutil.Problem {
	var problems []*genutil.Problem
	if u.Name != nil {
		if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_NAME, *u.Name, cfg.TreeNameMaxLen, 1, true); problem != nil {
			problems = append(problems, problem)
		}
	}
	if u.Description != nil {
		if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_DESCRIPTION, *u.Description, cfg.TreeDescriptionMaxLen, 1, false); problem != nil {
			problems = append(problems, problem)
		}
	}
	if u.Questions != nil {
		message := getQuestionsProblem(cfg, *u.Questions, 1)
		if count := CountQuestions(*u.Questions); message == "" && count > maxQuestions {
			message = fmt.Sprintf("There can be at most %d questions, and there are %d", maxQuestions, count)
		}
		if message != "" {
			problems = append(problems, &genutil.Problem{
				ProblemType: genutil.ProblemType_INVALID_INPUT, Message: message, Field: new(genutil.Field_QUESTIONS),
			})
		}
	}
	return problems
}

// getQuestionsProblem finds the first thing that is wrong. The message says where it is,
// because the field is the same for all of them. Empty if nothing is wrong.
func getQuestionsProblem(cfg *config.ServerConfig, questions []Question, level int) string {
	if len(questions) > 0 && level > maxLevels {
		return fmt.Sprintf("Questions can follow each other at most %d levels deep. This one is too deep: %s", maxLevels, questions[0].Text)
	}
	for _, question := range questions {
		if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_QUESTIONS, question.Text, cfg.TreeQuestionMaxLen, 1, true); problem != nil {
			if question.Text == "" {
				return "A question is empty"
			}
			return fmt.Sprintf("%s: %s", problem.Message, question.Text)
		}
		if count := len(question.Options); count == 1 || count > maxOptions {
			return fmt.Sprintf("A question needs 2 to %d options, or none if it's open: %s", maxOptions, question.Text)
		}
		if len(question.Options) == 0 && len(question.NotMentioned) > 0 {
			return fmt.Sprintf("Without options, no questions can follow this one: %s", question.Text)
		}
		seen := map[string]bool{}
		for _, option := range question.Options {
			if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_QUESTIONS, option.Text, cfg.TreeQuestionMaxLen, 1, true); problem != nil {
				if option.Text == "" {
					return fmt.Sprintf("An option is empty in: %s", question.Text)
				}
				return fmt.Sprintf("%s: %s", problem.Message, option.Text)
			}
			key := strings.ToLower(option.Text)
			if seen[key] {
				return fmt.Sprintf("The option %s is there twice in: %s", option.Text, question.Text)
			}
			seen[key] = true
			if message := getQuestionsProblem(cfg, option.Questions, level+1); message != "" {
				return message
			}
		}
		if message := getQuestionsProblem(cfg, question.NotMentioned, level+1); message != "" {
			return message
		}
	}
	return ""
}

// CountQuestions counts all of them, also the ones that follow another one
func CountQuestions(questions []Question) int {
	count := len(questions)
	for _, question := range questions {
		for _, option := range question.Options {
			count += CountQuestions(option.Questions)
		}
		count += CountQuestions(question.NotMentioned)
	}
	return count
}

// QuestionsFromProto converts and trims what a client sent. Not validated, see
// Update.GetProblems.
func QuestionsFromProto(questions []*gentree.Question) []Question {
	// Not nil, that would be saved as null
	converted := []Question{}
	for _, question := range questions {
		options := []Option{}
		for _, option := range question.GetOptions() {
			options = append(options, Option{Text: strings.TrimSpace(option.GetText()), Questions: QuestionsFromProto(option.GetQuestions())})
		}
		converted = append(converted, Question{
			Text: strings.TrimSpace(question.GetText()), Options: options, NotMentioned: QuestionsFromProto(question.GetNotMentioned()),
		})
	}
	return converted
}

func questionsToProto(questions []Question) []*gentree.Question {
	var converted []*gentree.Question
	for _, question := range questions {
		var options []*gentree.Option
		for _, option := range question.Options {
			options = append(options, &gentree.Option{Text: option.Text, Questions: questionsToProto(option.Questions)})
		}
		converted = append(converted, &gentree.Question{Text: question.Text, Options: options, NotMentioned: questionsToProto(question.NotMentioned)})
	}
	return converted
}

// ToProto converts the tree to what we send to this user. Without questions if they
// weren't read from the database.
func (t *DBTree) ToProto(user uuid.UUID) *gentree.Tree {
	return &gentree.Tree{
		Uuid:          t.UUID.String(),
		Name:          t.Name,
		Description:   t.Description,
		Updated:       t.Updated,
		QuestionCount: int32(t.QuestionCount),
		Questions:     questionsToProto(t.Questions),
		OwnerUuid:     t.OwnerUUID.String(),
		OwnerUsername: t.OwnerUsername,
		IsFavorite:    t.IsFavorite && t.OwnerUUID == user,
	}
}

// ApplyIndexes creates the indexes on the question trees collection. Does nothing if they
// already exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "owner_uuid", Value: 1}},
	})
	if err != nil {
		log.Error("Unable to apply question tree indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
