package aiclient

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/analysis/v1"
)

// Analyze gets the answers to questions about a transcription. Blocks until every question
// that applies has one.
//
// # Parameters
//
//   - ctx: Cancel it to stop right away
//   - url: URL of transcription-ai
//   - said: In order
//   - questions: See analysis.Flatten
//   - known: Answers that are there already, by the index of their question. Those questions aren't asked.
//   - receive: Gets new answers, by the index of their question. An error stops it.
//
// # Returns
//
//   - error: A status that is safe to send to clients. Nil if there are no more answers.
func Analyze(ctx context.Context, url string, said []transcription.Chunk, questions []analysis.Question, known map[int]analysis.Answer, receive func(map[int]analysis.Answer) error) error {
	const what = "analysis"
	conn, err := microphoneclient.Dial(url)
	if err != nil {
		return makeQuestionSafe(ctx, url, what, err)
	}
	defer conn.Close()

	req := &genbackend.AnalyzeRequest{}
	for _, chunk := range said {
		req.Lines = append(req.Lines, &genbackend.Line{TimeMs: chunk.TimeDiffMs, Text: chunk.Text})
	}
	for _, question := range questions {
		converted := &genbackend.Question{Text: question.Text, Options: question.Options}
		if question.Parent != nil {
			converted.Parent = &genbackend.Parent{Question: int32(*question.Parent), Option: question.ParentOption}
		}
		req.Questions = append(req.Questions, converted)
	}
	for _, index := range slices.Sorted(maps.Keys(known)) {
		converted := &genbackend.Answer{Question: int32(index)}
		if answer := known[index]; answer.Option != nil {
			converted.Result = &genbackend.Answer_Option{Option: *answer.Option}
		} else if answer.Text != nil && strings.TrimSpace(*answer.Text) != "" {
			// A blank text would be refused
			converted.Result = &genbackend.Answer_Text{Text: *answer.Text}
		}
		req.Known = append(req.Known, converted)
	}
	// Stops it on the other side too if we leave early
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := genbackend.NewAnalysisBackendClient(conn).Analyze(ctx, req)
	if err != nil {
		return makeQuestionSafe(ctx, url, what, err)
	}
	for {
		response, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return makeQuestionSafe(ctx, url, what, err)
		}
		answers := map[int]analysis.Answer{}
		for _, answer := range response.GetAnswers() {
			index := int(answer.GetQuestion())
			converted := analysis.Answer{Confidence: answer.Confidence}
			switch result := answer.GetResult().(type) {
			case *genbackend.Answer_Option:
				converted.Option = &result.Option
			case *genbackend.Answer_Text:
				converted.Text = &result.Text
			}
			if index < 0 || index >= len(questions) || converted.Option != nil && (*converted.Option < 0 || int(*converted.Option) >= len(questions[index].Options)) {
				log.Error("transcription-ai at %s answered a question that doesn't exist", url)
				return status.Error(codes.Unavailable, "The AI is offline or has a problem.")
			}
			// It could have been corrected, so never replace it
			if _, isKnown := known[index]; !isKnown {
				answers[index] = converted
			}
		}
		if len(answers) == 0 {
			continue
		}
		if err := receive(answers); err != nil {
			return err
		}
	}
}
