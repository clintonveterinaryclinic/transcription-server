package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// open is an open question
func open(text string) *gentree.Question { return &gentree.Question{Text: text} }

// choice is a question with these options, and what follows the first one
func choice(text string, options []string, follow ...*gentree.Question) *gentree.Question {
	question := open(text)
	for _, option := range options {
		question.Options = append(question.Options, &gentree.Option{Text: option})
	}
	question.Options[0].Questions = follow
	return question
}

// TestTrees checks adding, copying, changing, and deleting question trees, who can do
// that, and that everyone sees all of them
//
// # Parameters
//
//   - t:
func TestTrees(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tree.ApplyIndexes(ctx, db)
	owner, other := addListener(t, db, time.Minute), addListener(t, db, time.Minute)
	check := func(name string, problem *genutil.Problem, field genutil.Field, message string) {
		t.Helper()
		if !strings.Contains(problem.GetMessage(), message) || (problem == nil) != (message == "") || problem.GetField() != field {
			t.Errorf("%s: got %v, want %q", name, problem, message)
		}
	}
	first := func(problems *genutil.ProblemList) *genutil.Problem {
		if problems == nil {
			return nil
		}
		return problems.Problems[0]
	}

	heart := choice("How was the heartbeat?", []string{"Abnormal - fast", "Normal"}, choice("Regular?", []string{"Yes", "No"}, open("What was the rate?")))
	heart.NotMentioned = []*gentree.Question{open("Why not?")}
	added, problems := SvcAddTree(ctx, db, owner, &gentree.AddTreeRequest{Name: " Exam 10 ", Description: new(" "), Questions: []*gentree.Question{heart, open(" Temperature? ")}})
	check("add", first(problems), genutil.Field_NO_FIELD, "")
	if added.Name != "Exam 10" || added.Description != nil || added.OwnerUUID != owner.UUID || added.QuestionCount != 5 || added.Updated == 0 {
		t.Fatalf("added %+v", added)
	}
	id := added.UUID.String()
	found, problems := SvcGetTree(ctx, db, &gentree.GetTreeRequest{TreeUuid: id})
	check("get", first(problems), genutil.Field_NO_FIELD, "")
	want := &gentree.Tree{
		Uuid: id, Name: "Exam 10", Updated: added.Updated, QuestionCount: 5, OwnerUuid: owner.UUID.String(), OwnerUsername: owner.Username,
		Questions: []*gentree.Question{heart, open("Temperature?")},
	}
	if got := found.ToProto(owner.UUID); !proto.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Copies are separate, and only the owner can change one
	copied, problems := SvcCopyTree(ctx, db, other, &gentree.CopyTreeRequest{TreeUuid: id})
	check("copy", first(problems), genutil.Field_NO_FIELD, "")
	if copied.UUID == added.UUID || copied.OwnerUUID != other.UUID || copied.OwnerUsername != other.Username || copied.QuestionCount != 5 {
		t.Errorf("copied %+v", copied)
	}
	_, problems = SvcEditTree(ctx, db, other, &gentree.EditTreeRequest{TreeUuid: id, Name: new("Mine")})
	check("edit of someone else", first(problems), genutil.Field_TREE_UUID, "belongs to someone else")
	check("delete of someone else", SvcDeleteTree(ctx, db, other, &gentree.DeleteTreeRequest{TreeUuid: id}), genutil.Field_TREE_UUID, "belongs to someone else")
	edited, problems := SvcEditTree(ctx, db, other, &gentree.EditTreeRequest{TreeUuid: copied.UUID.String(), Name: new("Exam 2"), Description: new("Short"), Questions: &gentree.QuestionList{}})
	check("edit", first(problems), genutil.Field_NO_FIELD, "")
	if edited.Name != "Exam 2" || *edited.Description != "Short" || edited.QuestionCount != 0 || len(edited.Questions) != 0 {
		t.Errorf("edited %+v", edited)
	}
	edited, problems = SvcEditTree(ctx, db, other, &gentree.EditTreeRequest{TreeUuid: copied.UUID.String(), Description: new("")})
	check("remove the description", first(problems), genutil.Field_NO_FIELD, "")
	if edited.Name != "Exam 2" || edited.Description != nil {
		t.Errorf("edited %+v", edited)
	}

	// Favorites are only for the owner, and copies aren't
	if _, problems := SvcEditTree(ctx, db, other, &gentree.EditTreeRequest{TreeUuid: id, IsFavorite: new(true)}); problems == nil {
		t.Error("made the tree of someone else a favorite")
	}
	favorite, problems := SvcEditTree(ctx, db, owner, &gentree.EditTreeRequest{TreeUuid: id, IsFavorite: new(true)})
	check("favorite", first(problems), genutil.Field_NO_FIELD, "")
	if !favorite.ToProto(owner.UUID).IsFavorite || favorite.ToProto(other.UUID).IsFavorite || favorite.Name != "Exam 10" {
		t.Errorf("favorite %+v", favorite)
	}
	if favorite, problems = SvcCopyTree(ctx, db, owner, &gentree.CopyTreeRequest{TreeUuid: id}); problems != nil || favorite.IsFavorite {
		t.Errorf("copied a favorite: %+v %v", favorite, problems)
	} else if problem := SvcDeleteTree(ctx, db, owner, &gentree.DeleteTreeRequest{TreeUuid: favorite.UUID.String()}); problem != nil {
		t.Error(problem)
	}

	// Also without any privileges
	if _, err := db.Collection(user.Collection).UpdateByID(ctx, owner.UUID, bson.M{"$set": bson.M{"privileges": genuser.Privileges_NONE}}); err != nil {
		t.Fatal(err)
	}
	sent := 0
	err := SvcWatchTrees(ctx, db, owner, withToken, func(response *gentree.WatchTreesResponse) error {
		if sent++; sent == 1 {
			if len(response.Trees) != 2 || response.Trees[0].Name != "Exam 2" || response.Trees[1].QuestionCount != 5 || response.Trees[1].Questions != nil {
				t.Errorf("got %v", response.Trees)
			}
			go SvcDeleteTree(ctx, db, owner, &gentree.DeleteTreeRequest{TreeUuid: id})
			return nil
		}
		if len(response.Trees) != 1 {
			t.Errorf("got %v after deleting one", response.Trees)
		}
		return status.Error(codes.Canceled, "")
	})
	if status.Code(err) != codes.Canceled {
		t.Errorf("ended with %v", err)
	}
	check("delete again", SvcDeleteTree(ctx, db, owner, &gentree.DeleteTreeRequest{TreeUuid: id}), genutil.Field_TREE_UUID, "not found")
	_, problems = SvcGetTree(ctx, db, &gentree.GetTreeRequest{TreeUuid: "x"})
	check("invalid UUID", first(problems), genutil.Field_TREE_UUID, "UUID")

	// Everything that isn't allowed
	deep := open("deep")
	for range 10 {
		deep = choice("deep", []string{"a", "b"}, deep)
	}
	var many []*gentree.Question
	for range 501 {
		many = append(many, open("?"))
	}
	for message, question := range map[string]*gentree.Question{
		"A question is empty":     open(" "),
		"at most 200":             open(strings.Repeat("a", 201)),
		"2 to 20 options":         choice("Only one", []string{"a"}),
		"An option is empty in":   choice("Empty", []string{"a", " "}),
		"is there twice":          choice("Twice", []string{"a", "A "}),
		"10 levels":               deep,
		"no questions can follow": {Text: "Open", NotMentioned: []*gentree.Question{open("?")}},
		"question is empty":       {Text: "Kind?", Options: choice("", []string{"a", "b"}).Options, NotMentioned: []*gentree.Question{open("")}},
		"at most 500":             choice("Many", []string{"a", "b"}, many...),
	} {
		_, problems := SvcAddTree(ctx, db, other, &gentree.AddTreeRequest{Name: "Bad", Questions: []*gentree.Question{question}})
		check(message, first(problems), genutil.Field_QUESTIONS, message)
	}
	_, problems = SvcAddTree(ctx, db, other, &gentree.AddTreeRequest{Description: new(strings.Repeat("a", 501)), Questions: []*gentree.Question{open("")}})
	if len(problems.GetProblems()) != 3 {
		t.Errorf("got %v, want a problem for every field", problems)
	}
	// The most that fits has to be possible
	if _, problems := SvcAddTree(ctx, db, other, &gentree.AddTreeRequest{Name: "Deep", Questions: []*gentree.Question{deep.Options[0].Questions[0]}}); problems != nil {
		t.Errorf("10 levels: %v", problems)
	}
}
