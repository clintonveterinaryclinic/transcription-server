package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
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
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// The questions of every analysis in these tests, by their index
const (
	animal  = iota // Cat or Dog
	indoors        // After Cat: Yes or No
	window         // After Yes: Open or Closed
	screen         // After Open
	why            // If the window wasn't mentioned
	walks          // After Dog
	weight
)

func correctionQuestions() []tree.Question {
	ask := func(text string) tree.Question { return tree.Question{Text: text} }
	return []tree.Question{
		{Text: "animal", Options: []tree.Option{
			{Text: "Cat", Questions: []tree.Question{{Text: "indoors", Options: []tree.Option{
				{Text: "Yes", Questions: []tree.Question{{
					Text:         "window",
					Options:      []tree.Option{{Text: "Open", Questions: []tree.Question{ask("screen")}}, {Text: "Closed"}},
					NotMentioned: []tree.Question{ask("why")},
				}}},
				{Text: "No"},
			}}}},
			{Text: "Dog", Questions: []tree.Question{ask("walks")}},
		}},
		ask("weight"),
	}
}

func picked(option int32) analysis.Answer {
	return analysis.Answer{Option: &option, Confidence: new(float32(0.5))}
}
func wrote(text string) analysis.Answer { return analysis.Answer{Text: &text} }

// corrected is an answer that someone else corrected before
func corrected(answer analysis.Answer) analysis.Answer {
	answer.Confidence, answer.CorrectedBy = nil, new("before")
	return answer
}

// corrections has what the tests of corrections need
type corrections struct {
	t      *testing.T
	ctx    context.Context
	db     *mongo.Database
	doctor *user.DBUser
	said   uuid.UUID
}

func newCorrections(t *testing.T) *corrections {
	t.Helper()
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	said := transcription.DBTranscription{UUID: uuid.New(), RoomUUID: uuid.New(), RoomName: "Exam 1", State: stopped, Chunks: []transcription.Chunk{{Text: "said"}}}
	if problem := repository.AddTranscription(ctx, db, said); problem != nil {
		t.Fatal(problem)
	}
	return &corrections{t: t, ctx: ctx, db: db, doctor: addListener(t, db, time.Minute), said: said.UUID}
}

func (c *corrections) add(state genanalysis.AnalysisState, answers map[int]analysis.Answer) uuid.UUID {
	c.t.Helper()
	added := analysis.DBAnalysis{UUID: uuid.New(), TranscriptionUUID: c.said, Questions: correctionQuestions(), State: state, Turn: 1, Answers: map[string]analysis.Answer{}}
	if state == genanalysis.AnalysisState_FAILED {
		added.Problem = new("The AI is offline or has a problem.")
	}
	for question, answer := range answers {
		added.Answers[analysis.AnswerKey(question)] = answer
	}
	if problem := repository.AddAnalysis(c.ctx, c.db, added); problem != nil {
		c.t.Fatal(problem)
	}
	return added.UUID
}

func (c *corrections) option(id uuid.UUID, question int, option int32) (*analysis.DBAnalysis, *genutil.Problem) {
	return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{
		AnalysisUuid: id.String(), Question: int32(question), Result: &genanalysis.CorrectAnswerRequest_Option{Option: option}})
}

func (c *corrections) text(id uuid.UUID, question int, text string) (*analysis.DBAnalysis, *genutil.Problem) {
	return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{
		AnalysisUuid: id.String(), Question: int32(question), Result: &genanalysis.CorrectAnswerRequest_Text{Text: text}})
}

func (c *corrections) notMentioned(id uuid.UUID, question int) (*analysis.DBAnalysis, *genutil.Problem) {
	return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{
		AnalysisUuid: id.String(), Question: int32(question), Result: &genanalysis.CorrectAnswerRequest_NotMentioned{NotMentioned: true}})
}

func (c *corrections) again(id uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) {
	return SvcAnalyzeAgain(c.ctx, c.db, c.doctor, &genanalysis.AnalyzeAgainRequest{AnalysisUuid: id.String()})
}

// see is everything that is saved, also answers to questions that don't apply. An answer
// from the AI has a ?, one of the doctor in the test a !, and one from before a *.
func (c *corrections) see(id uuid.UUID) string {
	c.t.Helper()
	found, problem := repository.FindAnalysis(c.ctx, c.db, id)
	if problem != nil || found == nil {
		c.t.Fatal(found, problem)
	}
	parts := []string{found.State.String()}
	for i, question := range analysis.Flatten(found.Questions) {
		answer, answered := found.Answers[analysis.AnswerKey(i)]
		if !answered {
			continue
		}
		part := question.Text + "=-"
		if answer.Option != nil {
			part = question.Text + "=" + question.Options[*answer.Option]
		} else if answer.Text != nil {
			part = question.Text + "=" + *answer.Text
		}
		switch {
		case answer.CorrectedBy == nil:
			part += "?"
		case *answer.CorrectedBy == c.doctor.Username:
			part += "!"
		default:
			part += "*"
		}
		if answer.CorrectedBy != nil && answer.Confidence != nil {
			part += " with a confidence"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

// TestCorrections checks what a correction throws out, what is asked after it, and what
// stays when everything is asked again
//
// # Parameters
//
//   - t:
func TestCorrections(t *testing.T) {
	c := newCorrections(t)
	const running, done, failed = genanalysis.AnalysisState_RUNNING, genanalysis.AnalysisState_DONE, genanalysis.AnalysisState_FAILED
	// Every level below the animal has an answer, some of them corrected
	deep := map[int]analysis.Answer{
		animal: picked(0), indoors: corrected(picked(0)), window: picked(0), screen: corrected(wrote("torn")), weight: corrected(wrote("5 kg")),
	}
	with := func(answers map[int]analysis.Answer, question int, answer analysis.Answer) map[int]analysis.Answer {
		changed := maps.Clone(answers)
		changed[question] = answer
		return changed
	}
	type change = func(id uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem)
	option := func(question int, option int32) change {
		return func(id uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, question, option) }
	}
	text := func(question int, text string) change {
		return func(id uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) { return c.text(id, question, text) }
	}
	notMentioned := func(question int) change {
		return func(id uuid.UUID) (*analysis.DBAnalysis, *genutil.Problem) { return c.notMentioned(id, question) }
	}

	for name, test := range map[string]struct {
		state   genanalysis.AnalysisState
		answers map[int]analysis.Answer
		change  change
		want    string
	}{
		"another option throws out every level below": {done, deep, option(animal, 1), "RUNNING animal=Dog! weight=5 kg*"},
		"in the middle, what is above stays":          {done, deep, option(indoors, 1), "DONE animal=Cat? indoors=No! weight=5 kg*"},
		"not mentioned is another answer too":         {done, deep, notMentioned(window), "RUNNING animal=Cat? indoors=Yes* window=-! weight=5 kg*"},
		"the same option throws out nothing":          {done, deep, option(animal, 0), "DONE animal=Cat! indoors=Yes* window=Open? screen=torn* weight=5 kg*"},
		"the same text":                               {done, deep, text(screen, " torn "), "DONE animal=Cat? indoors=Yes* window=Open? screen=torn! weight=5 kg*"},
		"not mentioned again": {done, with(with(deep, window, analysis.Answer{}), why, wrote("rain")), notMentioned(window),
			"DONE animal=Cat? indoors=Yes* window=-! screen=torn* why=rain? weight=5 kg*"},
		"text of an open question":         {done, deep, text(weight, "6 kg"), "DONE animal=Cat? indoors=Yes* window=Open? screen=torn* weight=6 kg!"},
		"without an answer yet":            {running, map[int]analysis.Answer{animal: picked(1)}, text(walks, "daily"), "RUNNING animal=Dog? walks=daily!"},
		"the last one that was missing":    {running, map[int]analysis.Answer{animal: picked(1), weight: wrote("9 kg")}, text(walks, "daily"), "DONE animal=Dog? walks=daily! weight=9 kg?"},
		"after it failed, it goes on":      {failed, map[int]analysis.Answer{animal: picked(1)}, text(weight, "9 kg"), "RUNNING animal=Dog? weight=9 kg!"},
		"again keeps what is above":        {done, deep, c.again, "DONE animal=Cat? indoors=Yes* window=Open? screen=torn* weight=5 kg*"},
		"again throws out what isn't kept": {done, with(with(deep, screen, wrote("fine")), weight, wrote("4 kg")), c.again, "RUNNING animal=Cat? indoors=Yes*"},
		"again without corrections":        {done, map[int]analysis.Answer{animal: picked(1), walks: wrote("daily"), weight: wrote("9 kg")}, c.again, "RUNNING"},
		"again forgets what doesn't apply": {done, map[int]analysis.Answer{animal: picked(1), indoors: corrected(picked(0)), walks: wrote("daily"), weight: wrote("9 kg")}, c.again, "RUNNING"},
	} {
		id := c.add(test.state, test.answers)
		changed, problem := test.change(id)
		if problem != nil {
			t.Errorf("%s: %v", name, problem)
			continue
		}
		if got := c.see(id); got != test.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, test.want)
		}
		if changed.Turn != 2 || changed.Problem != nil {
			t.Errorf("%s: got turn %d with problem %v", name, changed.Turn, changed.Problem)
		}
	}

	// What was thrown out doesn't come back
	id := c.add(done, deep)
	c.option(id, animal, 1)
	c.option(id, animal, 0)
	if got := c.see(id); got != "RUNNING animal=Cat! weight=5 kg*" {
		t.Errorf("after changing it back: %s", got)
	}

	// What clients get
	id = c.add(done, deep)
	changed, problem := c.option(id, indoors, 1)
	if problem != nil {
		t.Fatal(problem)
	}
	var got []string
	for _, question := range changed.ToProto().Questions {
		got = append(got, fmt.Sprint(question.Index, " ", question.Answer.GetCorrectedBy()))
	}
	if want := []string{"0 ", "1 " + c.doctor.Username, "6 before"}; !slices.Equal(got, want) {
		t.Errorf("clients got %v, want %v", got, want)
	}
}

// TestRefusedCorrections checks that nothing changes if a correction isn't possible
//
// # Parameters
//
//   - t:
func TestRefusedCorrections(t *testing.T) {
	c := newCorrections(t)
	id := c.add(genanalysis.AnalysisState_RUNNING, map[int]analysis.Answer{animal: picked(1)})
	before := c.see(id)
	const invalid, unavailable, notFound = genutil.ProblemType_INVALID_INPUT, genutil.ProblemType_UNAVAILABLE, genutil.ProblemType_NOT_FOUND
	for name, test := range map[string]struct {
		change      func() (*analysis.DBAnalysis, *genutil.Problem)
		problemType genutil.ProblemType
		field       genutil.Field
	}{
		"of another option":    {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, indoors, 0) }, unavailable, genutil.Field_QUESTION},
		"parent has no answer": {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, window, 0) }, unavailable, genutil.Field_QUESTION},
		"no such question":     {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.text(id, weight+1, "x") }, invalid, genutil.Field_QUESTION},
		"negative question":    {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.text(id, -1, "x") }, invalid, genutil.Field_QUESTION},
		"no such option":       {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, animal, 2) }, invalid, genutil.Field_ANSWER},
		"negative option":      {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, animal, -1) }, invalid, genutil.Field_ANSWER},
		"text with options":    {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.text(id, animal, "Dog") }, invalid, genutil.Field_ANSWER},
		"option without any":   {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(id, weight, 0) }, invalid, genutil.Field_ANSWER},
		"blank text":           {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.text(id, weight, " \n") }, invalid, genutil.Field_TEXT},
		"too long": {func() (*analysis.DBAnalysis, *genutil.Problem) {
			return c.text(id, weight, strings.Repeat("é", analysis.MaxAnswerLen+1))
		}, invalid, genutil.Field_TEXT},
		"no such analysis":      {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.option(uuid.New(), animal, 0) }, notFound, genutil.Field_ANALYSIS_UUID},
		"again while running":   {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.again(id) }, unavailable, genutil.Field_ANALYSIS_UUID},
		"again without a match": {func() (*analysis.DBAnalysis, *genutil.Problem) { return c.again(uuid.New()) }, notFound, genutil.Field_ANALYSIS_UUID},
		"no answer": {func() (*analysis.DBAnalysis, *genutil.Problem) {
			return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{AnalysisUuid: id.String()})
		}, invalid, genutil.Field_ANSWER},
		"not mentioned is false": {func() (*analysis.DBAnalysis, *genutil.Problem) {
			return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{AnalysisUuid: id.String(), Result: &genanalysis.CorrectAnswerRequest_NotMentioned{}})
		}, invalid, genutil.Field_ANSWER},
		"invalid UUID": {func() (*analysis.DBAnalysis, *genutil.Problem) {
			return SvcCorrectAnswer(c.ctx, c.db, c.doctor, &genanalysis.CorrectAnswerRequest{AnalysisUuid: "x"})
		}, invalid, genutil.Field_ANALYSIS_UUID},
		"again with an invalid UUID": {func() (*analysis.DBAnalysis, *genutil.Problem) {
			return SvcAnalyzeAgain(c.ctx, c.db, c.doctor, &genanalysis.AnalyzeAgainRequest{AnalysisUuid: "x"})
		}, invalid, genutil.Field_ANALYSIS_UUID},
	} {
		if changed, problem := test.change(); changed != nil || problem.GetProblemType() != test.problemType || problem.GetField() != test.field {
			t.Errorf("%s: got %v, %v", name, changed, problem)
		}
	}
	if found, _ := repository.FindAnalysis(c.ctx, c.db, id); c.see(id) != before || found.Turn != 1 {
		t.Errorf("changed to %s in turn %d", c.see(id), found.Turn)
	}
	if _, problem := c.text(id, weight, strings.Repeat("é", analysis.MaxAnswerLen)); problem != nil {
		t.Errorf("the longest text: %v", problem)
	}
}

// TestCorrectionsAtOnce checks that no correction is lost if there are several at the same
// time, and that they're decided from what is there by then
//
// # Parameters
//
//   - t:
func TestCorrectionsAtOnce(t *testing.T) {
	c := newCorrections(t)
	answers := map[int]analysis.Answer{animal: picked(0), indoors: picked(1), weight: wrote("5 kg")}

	// Someone else is always faster the first time
	id, tries := c.add(genanalysis.AnalysisState_DONE, answers), 0
	_, problem := repository.ChangeAnalysis(c.ctx, c.db, id, func(current *analysis.DBAnalysis) (analysis.Change, *genutil.Problem) {
		if tries++; tries == 1 {
			if _, problem := c.option(id, animal, 1); problem != nil {
				t.Error(problem)
			}
		}
		return current.Correct(weight, corrected(wrote("6 kg"))), nil
	})
	if got := c.see(id); problem != nil || tries != 2 || got != "RUNNING animal=Dog! weight=6 kg*" {
		t.Errorf("got %s after %d tries: %v", got, tries, problem)
	}

	// The AI saves an answer below it in between, in the same turn
	id = c.add(genanalysis.AnalysisState_RUNNING, map[int]analysis.Answer{animal: picked(0)})
	_, problem = repository.ChangeAnalysis(c.ctx, c.db, id, func(current *analysis.DBAnalysis) (analysis.Change, *genutil.Problem) {
		late := map[int]analysis.Answer{indoors: picked(0), weight: wrote("5 kg")}
		if problem := repository.AddAnswers(c.ctx, c.db, jobs.ID{UUID: id, Turn: 1}, late); problem != nil {
			t.Error(problem)
		}
		return current.Correct(animal, corrected(picked(1))), nil
	})
	if got := c.see(id); problem != nil || got != "RUNNING animal=Dog* weight=5 kg?" {
		t.Errorf("got %s: %v", got, problem)
	}

	id = c.add(genanalysis.AnalysisState_DONE, answers)
	var all sync.WaitGroup
	const each = 10
	for range each {
		all.Go(func() {
			if _, problem := c.option(id, animal, 1); problem != nil {
				t.Error(problem)
			}
		})
		all.Go(func() {
			if _, problem := c.text(id, weight, "6 kg"); problem != nil {
				t.Error(problem)
			}
		})
	}
	all.Wait()
	found, _ := repository.FindAnalysis(c.ctx, c.db, id)
	if got := c.see(id); got != "RUNNING animal=Dog! weight=6 kg!" || found.Turn != 1+2*each {
		t.Errorf("got %s in turn %d", got, found.Turn)
	}
}

// TestCorrectionsWithAI checks that the AI goes on with a correction right away, doesn't
// change it, and only gets asked what is left
//
// # Parameters
//
//   - t:
func TestCorrectionsWithAI(t *testing.T) {
	c := newCorrections(t)
	ai := aitest.Start(t)
	ai.Slow.Store(true)
	runCtx, cancel := context.WithCancel(c.ctx)
	ended := make(chan struct{})
	go func() { analyzer.Run(runCtx, c.db, ai.URL); close(ended) }()
	defer func() { cancel(); <-ended }()
	until := func(id uuid.UUID, want string) {
		t.Helper()
		microphonetest.Eventually(t, 5*time.Second, want, func() bool { return c.see(id) == want })
	}
	known := func() string {
		var all []string
		for _, answer := range ai.Analyzed.Load().Known {
			all = append(all, fmt.Sprintf("%d%t", answer.Question, answer.Result != nil))
		}
		return strings.Join(all, " ")
	}

	id := c.add(genanalysis.AnalysisState_RUNNING, nil)
	until(id, "RUNNING animal=Dog?")
	if _, problem := c.option(id, animal, 0); problem != nil {
		t.Fatal(problem)
	}
	// It was running already, so only the turn is different
	microphonetest.Eventually(t, 5*time.Second, "it starts again", func() bool { return known() == "0true" })
	if times := ai.TimesAsked.Load(); times != 2 {
		t.Errorf("asked %d times", times)
	}
	// Late answers of the first turn
	late := map[int]analysis.Answer{animal: picked(1), walks: wrote("late")}
	if problem := repository.AddAnswers(c.ctx, c.db, jobs.ID{UUID: id, Turn: 1}, late); problem != nil || c.see(id) != "RUNNING animal=Cat!" {
		t.Errorf("saved old answers: %s, %v", c.see(id), problem)
	}
	if problem := repository.FinishAnalysis(c.ctx, c.db, jobs.ID{UUID: id, Turn: 1}); problem != nil || c.see(id) != "RUNNING animal=Cat!" {
		t.Errorf("the first turn finished it: %s, %v", c.see(id), problem)
	}
	ai.Slow.Store(false)
	until(id, "DONE animal=Cat! indoors=No? weight=about weight?")

	// Only what follows the correction is asked
	if _, problem := c.option(id, indoors, 0); problem != nil {
		t.Fatal(problem)
	}
	until(id, "DONE animal=Cat! indoors=Yes! window=Closed? weight=about weight?")
	if got := known(); got != "0true 1true 6true" {
		t.Errorf("the AI got %s", got)
	}
	if _, problem := c.notMentioned(id, window); problem != nil {
		t.Fatal(problem)
	}
	until(id, "DONE animal=Cat! indoors=Yes! window=-! why=about why? weight=about weight?")
	if got := known(); got != "0true 1true 2false 6true" {
		t.Errorf("the AI got %s", got)
	}

	// Asking again keeps the corrections. The AI would have picked Dog and No.
	id = c.add(genanalysis.AnalysisState_DONE, map[int]analysis.Answer{animal: picked(0), indoors: picked(0), window: corrected(picked(0)), screen: wrote("old"), weight: wrote("old")})
	if _, problem := c.again(id); problem != nil {
		t.Fatal(problem)
	}
	until(id, "DONE animal=Cat? indoors=Yes? window=Open* screen=about screen? weight=about weight?")
}
