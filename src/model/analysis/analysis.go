package analysis

import (
	"context"
	"strconv"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
)

// Collection is where analyses are stored
const Collection = "analyses"

// Answer is to one question. Without an option or text, it wasn't mentioned.
type Answer struct {
	// Index of the option that was picked
	Option *int32 `bson:"option"`

	// To an open question
	Text *string `bson:"text"`

	// How sure the AI is, from 0 to 1. Nil for an open question.
	Confidence *float32 `bson:"confidence"`
}

// DBAnalysis is how analyses are represented in the database. All fields are immutable
// unless marked otherwise.
type DBAnalysis struct {
	// Generated when it's started
	UUID uuid.UUID `bson:"_id"`

	// Who started it. The username is copied, it's unique and never changes.
	UserUUID uuid.UUID `bson:"user_uuid"`
	Username string    `bson:"username"`

	TranscriptionUUID uuid.UUID `bson:"transcription_uuid"`

	// Copied, because trees can be changed and deleted. Questions are left out by everything
	// that doesn't need them.
	TreeUUID  uuid.UUID       `bson:"tree_uuid"`
	TreeName  string          `bson:"tree_name"`
	Questions []tree.Question `bson:"questions"`

	// Unix timestamp in seconds
	Created int64 `bson:"created"`

	// Mutable
	State genanalysis.AnalysisState `bson:"state"`

	// How many times it was started. Answers are only saved if this is still the same.
	// Mutable
	Turn int64 `bson:"turn"`

	// Why it doesn't go on. Safe to send to clients. Nil if nothing is wrong. Mutable
	Problem *string `bson:"problem"`

	// By the index of the question in Flatten. Saved as they come in, so there can be some
	// for questions that don't apply if it was tried again. Mutable
	Answers map[string]Answer `bson:"answers"`
}

// Question is one of the questions in a tree, without the ones that follow it
type Question struct {
	Text    string
	Options []string

	// The index of the question it follows. Nil if it's always asked.
	Parent *int

	// The index of the option of the parent that it follows. Nil for not mentioned.
	ParentOption *int32

	// How many questions it follows
	Depth int
}

// Flatten makes a list of a tree, in the order they are read. Questions are after the one
// they follow.
func Flatten(questions []tree.Question) []Question {
	var all []Question
	var add func(questions []tree.Question, parent *int, option *int32, depth int)
	add = func(questions []tree.Question, parent *int, option *int32, depth int) {
		for _, question := range questions {
			index := len(all)
			var texts []string
			for _, current := range question.Options {
				texts = append(texts, current.Text)
			}
			all = append(all, Question{Text: question.Text, Options: texts, Parent: parent, ParentOption: option, Depth: depth})
			for i, current := range question.Options {
				add(current.Questions, &index, new(int32(i)), depth+1)
			}
			add(question.NotMentioned, &index, nil, depth+1)
		}
	}
	add(questions, nil, nil, 0)
	return all
}

// AnswerKey is where the answer to a question is in Answers
func AnswerKey(question int) string { return strconv.Itoa(question) }

// ToProto converts it to what we send to clients. Only has the questions that apply. That's
// only known when there is an answer to the one they follow.
func (a *DBAnalysis) ToProto() *genanalysis.Analysis {
	converted := &genanalysis.Analysis{
		Uuid:              a.UUID.String(),
		UserUuid:          a.UserUUID.String(),
		Username:          a.Username,
		TranscriptionUuid: a.TranscriptionUUID.String(),
		TreeName:          a.TreeName,
		Created:           a.Created,
		State:             a.State,
		Problem:           a.Problem,
	}
	questions := Flatten(a.Questions)
	applies := make([]bool, len(questions))
	for i, question := range questions {
		if question.Parent != nil {
			parent, answered := a.Answers[AnswerKey(*question.Parent)]
			if !applies[*question.Parent] || !answered || !isSame(parent.Option, question.ParentOption) {
				continue
			}
		}
		applies[i] = true
		current := &genanalysis.AnsweredQuestion{Text: question.Text, Depth: int32(question.Depth), Options: question.Options}
		if answer, answered := a.Answers[AnswerKey(i)]; answered {
			current.Answer = &genanalysis.Answer{Confidence: answer.Confidence}
			if answer.Option != nil && int(*answer.Option) < len(question.Options) {
				current.Answer.Result = &genanalysis.Answer_Option{Option: question.Options[*answer.Option]}
			} else if answer.Text != nil {
				current.Answer.Result = &genanalysis.Answer_Text{Text: *answer.Text}
			}
		}
		converted.Questions = append(converted.Questions, current)
	}
	return converted
}

func isSame(a, b *int32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ApplyIndexes creates the indexes on the analyses collection. Does nothing if they already
// exist. Mongo always indexes _id by itself.
//
// # Parameters
//
//   - ctx:
//   - db:
func ApplyIndexes(ctx context.Context, db *mongo.Database) {
	_, err := db.Collection(Collection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		// To get the newest ones of a transcription
		{Keys: bson.D{{Key: "transcription_uuid", Value: 1}, {Key: "created", Value: -1}, {Key: "_id", Value: -1}}},
		// To get the ones that aren't done
		{
			Keys: bson.D{{Key: "state", Value: 1}},
			Options: options.Index().SetPartialFilterExpression(
				bson.D{{Key: "state", Value: genanalysis.AnalysisState_RUNNING}}),
		},
	})
	if err != nil {
		log.Error("Unable to apply analysis indexes. Something may be wrong with the database.")
		log.Abort("%v", err)
	}
}
