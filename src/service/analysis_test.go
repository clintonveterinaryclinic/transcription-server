package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/analyzer"
	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestAnalyses checks starting an analysis, what the AI gets, which questions are shown
// while the answers come in, that it survives a restart, and trying again
//
// # Parameters
//
//   - t:
func TestAnalyses(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	transcription.ApplyIndexes(ctx, db)
	tree.ApplyIndexes(ctx, db)
	analysis.ApplyIndexes(ctx, db)
	normal := jobs.RetryPeriod
	jobs.RetryPeriod = 30 * time.Millisecond
	defer func() { jobs.RetryPeriod = normal }()
	ai, recordings := aitest.Start(t), recorder.New(db, "")
	run := func() (stop func()) {
		runCtx, cancel := context.WithCancel(ctx)
		ended := make(chan struct{})
		go func() { analyzer.Run(runCtx, db, ai.URL); close(ended) }()
		return func() { cancel(); <-ended }
	}

	asker := addListener(t, db, time.Minute)
	setPrivileges := func(privileges genuser.Privileges) {
		t.Helper()
		if _, err := db.Collection(user.Collection).UpdateByID(ctx, asker.UUID, bson.M{"$set": bson.M{"privileges": privileges}}); err != nil {
			t.Fatal(err)
		}
		found, problem := repository.FindUserByUUID(ctx, db, asker.UUID)
		if problem != nil {
			t.Fatal(problem)
		}
		asker = found
	}
	setPrivileges(genuser.Privileges_STAFF)

	addTranscription := func(chunks ...transcription.Chunk) string {
		added := transcription.DBTranscription{UUID: uuid.New(), RoomUUID: uuid.New(), RoomName: "Exam 1", State: stopped, Chunks: append([]transcription.Chunk{}, chunks...)}
		if problem := repository.AddTranscription(ctx, db, added); problem != nil {
			t.Fatal(problem)
		}
		return added.UUID.String()
	}
	addTree := func(questions ...*gentree.Question) string {
		t.Helper()
		added, problems := SvcAddTree(ctx, db, asker, &gentree.AddTreeRequest{Name: "Checkup", Questions: questions})
		if problems != nil {
			t.Fatal(problems)
		}
		return added.UUID.String()
	}
	said := addTranscription(transcription.Chunk{TimeDiffMs: 2_000, Text: "later"}, transcription.Chunk{TimeDiffMs: 1_000, Text: "first"})
	unmentioned := choice("nothing about age", []string{"Young", "Old"}, open("old teeth"))
	unmentioned.NotMentioned = []*gentree.Question{open("why not")}
	animal := choice("Animal", []string{"Cat", "Dog"}, open("indoors"))
	animal.Options[1].Questions = []*gentree.Question{open("walks")}
	asked := addTree(
		animal,
		unmentioned,
		open("weight"),
	)

	start := func(transcriptionUUID, treeUUID string) (*analysis.DBAnalysis, *genutil.Problem) {
		started, problems := SvcStartAnalysis(ctx, db, recordings, asker, &genanalysis.StartAnalysisRequest{TranscriptionUuid: transcriptionUUID, TreeUuid: treeUUID})
		if problems != nil {
			return nil, problems.Problems[0]
		}
		return started, nil
	}
	for name, test := range map[string]struct {
		transcription, tree string
		field               genutil.Field
		message             string
	}{
		"invalid transcription": {"x", asked, genutil.Field_TRANSCRIPTION_UUID, "UUID"},
		"no transcription":      {uuid.NewString(), asked, genutil.Field_TRANSCRIPTION_UUID, "not found"},
		"empty transcription":   {addTranscription(), asked, genutil.Field_TRANSCRIPTION_UUID, "Nothing was said"},
		"invalid tree":          {said, "x", genutil.Field_TREE_UUID, "UUID"},
		"no tree":               {said, uuid.NewString(), genutil.Field_TREE_UUID, "not found"},
		"empty tree":            {said, addTree(), genutil.Field_TREE_UUID, "no questions"},
	} {
		if _, problem := start(test.transcription, test.tree); problem.GetField() != test.field || !strings.Contains(problem.GetMessage(), test.message) {
			t.Errorf("%s: got %v", name, problem)
		}
	}

	// What someone sees, one line for each question
	show := func(current *genanalysis.Analysis) string {
		lines := []string{current.State.String()}
		for _, question := range current.Questions {
			answer := "..."
			if question.Answer != nil {
				answer = "-"
				if question.Answer.Result != nil {
					answer = question.Answer.GetOption() + question.Answer.GetText()
				}
				if question.Answer.Confidence != nil {
					answer += fmt.Sprint(" ", *question.Answer.Confidence)
				}
			}
			lines = append(lines, fmt.Sprintf("%d %s: %s", question.Depth, question.Text, answer))
		}
		return strings.Join(lines, "\n")
	}
	see := func(id uuid.UUID) string {
		found, problem := repository.FindAnalysis(ctx, db, id)
		if problem != nil || found == nil {
			t.Fatal(found, problem)
		}
		return show(found.ToProto())
	}

	// It only shows what is known to apply, and goes on after a restart
	ai.Slow.Store(true)
	stop := run()
	started, problem := start(said, asked)
	if problem != nil {
		t.Fatal(problem)
	}
	const first = "RUNNING\n0 Animal: Dog 0.75\n1 walks: ...\n0 nothing about age: ...\n0 weight: ..."
	const all = "DONE\n0 Animal: Dog 0.75\n1 walks: about walks\n0 nothing about age: - 0.75\n1 why not: about why not\n0 weight: about weight"
	const soon = 5 * time.Second
	microphonetest.Eventually(t, soon, "there is one answer", func() bool { return see(started.UUID) == first })
	stop()
	if got := see(started.UUID); got != first {
		t.Errorf("after stopping: %s", got)
	}
	ai.Slow.Store(false)
	// Changing the tree doesn't change it
	if problem := SvcDeleteTree(ctx, db, asker, &gentree.DeleteTreeRequest{TreeUuid: asked}); problem != nil {
		t.Fatal(problem)
	}
	stop = run()
	defer func() { stop() }()
	var last string
	watch := func(id string) error {
		return SvcWatchAnalysis(ctx, db, asker, withToken, &genanalysis.WatchAnalysisRequest{AnalysisUuid: id}, func(response *genanalysis.WatchAnalysisResponse) error {
			last = show(response.Analysis)
			if response.Analysis.State == genanalysis.AnalysisState_DONE {
				setPrivileges(genuser.Privileges_GUEST)
			}
			return nil
		})
	}
	if err := watch(started.UUID.String()); status.Code(err) != codes.PermissionDenied || last != all {
		t.Errorf("ended with %v and\n%s", err, last)
	}
	setPrivileges(genuser.Privileges_STAFF)
	if err := watch(uuid.NewString()); status.Code(err) != codes.NotFound {
		t.Errorf("a missing one ended with %v", err)
	}
	if err := watch("x"); status.Code(err) != codes.InvalidArgument {
		t.Errorf("an invalid one ended with %v", err)
	}
	if req := ai.Analyzed.Load(); len(req.Lines) != 2 || req.Lines[0].Text != "first" || len(req.Questions) != 7 {
		t.Errorf("transcription-ai got %v", req)
	}

	// Trying again after it gave up
	if _, problem := SvcRetryAnalysis(ctx, db, &genanalysis.RetryAnalysisRequest{AnalysisUuid: started.UUID.String()}); problem.GetField() != genutil.Field_ANALYSIS_UUID {
		t.Errorf("started again while it was done: %v", problem)
	}
	ai.Broken.Store(true)
	ai.TimesAsked.Store(0)
	broken, problem := start(said, addTree(open("weight")))
	if problem != nil {
		t.Fatal(problem)
	}
	microphonetest.Eventually(t, soon, "it gives up", func() bool { return see(broken.UUID) == "FAILED\n0 weight: ..." })
	found, _ := repository.FindAnalysis(ctx, db, broken.UUID)
	if times := ai.TimesAsked.Load(); times != jobs.MaxTries || found.Problem == nil || *found.Problem != "The AI is offline or has a problem." {
		t.Errorf("tried %d times: %v", times, found.Problem)
	}
	ai.Broken.Store(false)
	if _, problem := SvcRetryAnalysis(ctx, db, &genanalysis.RetryAnalysisRequest{AnalysisUuid: broken.UUID.String()}); problem != nil {
		t.Fatal(problem)
	}
	microphonetest.Eventually(t, soon, "it works the second time", func() bool { return see(broken.UUID) == "DONE\n0 weight: about weight" })
	// Late answers of the first turn
	if problem := repository.AddAnswers(ctx, db, jobs.ID{UUID: broken.UUID, Turn: 1}, map[int]analysis.Answer{0: {}}); problem != nil || see(broken.UUID) != "DONE\n0 weight: about weight" {
		t.Errorf("saved an old answer: %v", problem)
	}

	list := SvcGetAnalyses(ctx, db, &genanalysis.GetAnalysesRequest{TranscriptionUuid: said}).GetAnalyses().GetAnalyses()
	if len(list) != 2 || len(list[0].Questions)+len(list[1].Questions) != 0 || list[0].TreeName != "Checkup" || list[0].Username != asker.Username {
		t.Errorf("got %v", list)
	}
	if problems := SvcGetAnalyses(ctx, db, &genanalysis.GetAnalysesRequest{TranscriptionUuid: "x"}).GetProblems(); problems == nil {
		t.Error("got the analyses of an invalid transcription")
	}
}
