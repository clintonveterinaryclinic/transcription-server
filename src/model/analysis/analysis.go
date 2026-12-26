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

	// How sure the AI is, from 0 to 1. Nil for an open question, and if it was corrected.
	Confidence *float32 `bson:"confidence"`

	// Username of who corrected it. The AI never changes it then. Nil if it's from the AI.
	CorrectedBy *string `bson:"corrected_by"`
}

// MaxAnswerLen is the longest answer that someone can write, in characters
const MaxAnswerLen = 2000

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

	// How many times it was started or corrected. The AI's answers are only saved if this is
	// still the same. Mutable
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

// Applying is which questions apply. That's only known when there is an answer to the one
// they follow.
//
// # Parameters
//
//   - questions: From Flatten
//
// # Returns
//
//   - []bool: By the index of the question
func (a *DBAnalysis) Applying(questions []Question) []bool {
	applies := make([]bool, len(questions))
	for i, question := range questions {
		if question.Parent != nil {
			parent, answered := a.Answers[AnswerKey(*question.Parent)]
			if !applies[*question.Parent] || !answered || !isSame(parent.Option, question.ParentOption) {
				continue
			}
		}
		applies[i] = true
	}
	return applies
}

// Known is every answer to a question that applies, by the index of the question. The AI
// doesn't have to answer those again.
func (a *DBAnalysis) Known() map[int]Answer {
	known := map[int]Answer{}
	for i, applies := range a.Applying(Flatten(a.Questions)) {
		if answer, answered := a.Answers[AnswerKey(i)]; applies && answered {
			known[i] = answer
		}
	}
	return known
}

// IsComplete is if every question that applies has an answer
func (a *DBAnalysis) IsComplete() bool {
	for i, applies := range a.Applying(Flatten(a.Questions)) {
		if _, answered := a.Answers[AnswerKey(i)]; applies && !answered {
			return false
		}
	}
	return true
}

// Change is what happens to the answers of an analysis, by the index of the question
type Change struct {
	Set    map[int]Answer
	Remove []int
}

// Correct makes the change for a correction. If it's another answer than before, then
// everything below the question is removed, also what was corrected, because it followed an
// answer that was wrong.
//
// # Parameters
//
//   - question: Index of a question that applies
//   - answer: Valid for that question
//
// # Returns
//
//   - Change:
func (a *DBAnalysis) Correct(question int, answer Answer) Change {
	change := Change{Set: map[int]Answer{question: answer}}
	before, answered := a.Answers[AnswerKey(question)]
	if answered && isSame(before.Option, answer.Option) && isSame(before.Text, answer.Text) {
		return change
	}
	// Also the ones without an answer, the AI could be saving one right now
	below := map[int]bool{question: true}
	for i, current := range Flatten(a.Questions) {
		if current.Parent != nil && below[*current.Parent] {
			below[i] = true
			change.Remove = append(change.Remove, i)
		}
	}
	return change
}

// AskAgain makes the change to answer everything again, except for what was corrected.
// Whoever corrected an answer agreed with the ones it follows, so those stay too.
func (a *DBAnalysis) AskAgain() Change {
	questions, known, keep := Flatten(a.Questions), a.Known(), map[int]bool{}
	for i, answer := range known {
		if answer.CorrectedBy == nil {
			continue
		}
		for current := &i; current != nil; current = questions[*current].Parent {
			keep[*current] = true
		}
	}
	change := Change{}
	for i := range questions {
		if _, answered := a.Answers[AnswerKey(i)]; answered && !keep[i] {
			change.Remove = append(change.Remove, i)
		}
	}
	return change
}

// ToProto converts it to what we send to clients. Only has the questions that apply.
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
	applies := a.Applying(questions)
	for i, question := range questions {
		if !applies[i] {
			continue
		}
		current := &genanalysis.AnsweredQuestion{Text: question.Text, Depth: int32(question.Depth), Options: question.Options, Index: int32(i)}
		if answer, answered := a.Answers[AnswerKey(i)]; answered {
			current.Answer = &genanalysis.Answer{Confidence: answer.Confidence, CorrectedBy: answer.CorrectedBy}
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

func isSame[T comparable](a, b *T) bool {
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
