package answerer

import (
	"context"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/jobs"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
)

// TestAnswerer answers with a fake transcription-ai. Checks a restart of the server, the
// draft, trying again, giving up, and that there is only one answer for each message.
//
// # Parameters
//
//   - t:
func TestAnswerer(t *testing.T) {
	db, ctx := mongotest.NewDB(t), t.Context()
	chat.ApplyIndexes(ctx, db)
	jobs.RetryPeriod = 30 * time.Millisecond
	ai := aitest.Start(t)

	message := func(text string) chat.Chunk { return chat.Chunk{Actor: genchat.Actor_USER, Text: text, Time: 1} }
	add := func(text string) chat.DBChat {
		added := chat.DBChat{
			UUID: uuid.New(), UserUUID: uuid.New(), State: genchat.ChatState_ANSWERING, Turn: 1,
			Chunks: []chat.Chunk{{Actor: genchat.Actor_CONTEXT, Text: "context"}, message(text)},
		}
		if problem := repository.AddChat(ctx, db, added); problem != nil {
			t.Fatal(problem)
		}
		return added
	}
	find := func(added chat.DBChat) (chat.DBChat, string) {
		found, problem := repository.FindChat(ctx, db, added.UUID)
		chunks, chunksProblem := repository.GetChatChunks(ctx, db, added.UUID, 0)
		if problem != nil || chunksProblem != nil || found == nil {
			t.Fatal(found, problem, chunksProblem)
		}
		return *found, chunks[len(chunks)-1].Text
	}
	isAnswered := func(added chat.DBChat, want string) func() bool {
		return func() bool {
			found, last := find(added)
			return found.State == genchat.ChatState_READY && found.Problem == nil && last == want
		}
	}
	const soon = 5 * time.Second

	// Already there, like after a restart of the server
	before := add("before")
	answerer := New(db, ai.URL)
	runCtx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { answerer.Run(runCtx); close(ended) }()
	defer func() { stop(); <-ended }()
	microphonetest.Eventually(t, soon, "it goes on after a restart", isAnswered(before, "You said: before"))
	if asked := *ai.Asked.Load(); len(asked) != 2 || asked[0].Actor != genchat.Actor_CONTEXT || asked[1].Text != "before" {
		t.Errorf("transcription-ai got %v", asked)
	}

	// While another one is slow, and again right after that
	ai.Slow.Store(true)
	slow := add("slow")
	microphonetest.Eventually(t, soon, "there is a draft", func() bool { draft, _ := answerer.Draft(slow.UUID); return draft == "You said: " })
	again := message("again")
	if _, problem := repository.AskAgain(ctx, db, slow.UUID, slow.UserUUID, &again); problem == nil {
		t.Error("sent a message while it was answering")
	}
	ai.Slow.Store(false)
	microphonetest.Eventually(t, soon, "it's answered", isAnswered(slow, "You said: slow"))
	if _, problem := repository.AskAgain(ctx, db, slow.UUID, slow.UserUUID, &again); problem != nil {
		t.Error(problem)
	}
	microphonetest.Eventually(t, soon, "the next one is answered too", isAnswered(slow, "You said: again"))
	microphonetest.Eventually(t, soon, "the draft is gone", func() bool { draft, _ := answerer.Draft(slow.UUID); return draft == "" })
	if problem := repository.AddAnswer(ctx, db, slow.UUID, 2, message("late")); problem != nil {
		t.Error(problem)
	}
	if _, last := find(slow); last != "You said: again" {
		t.Errorf("a second answer was saved: %q", last)
	}

	// It gives up after a few times
	ai.Broken.Store(true)
	ai.TimesAsked.Store(0)
	broken := add("broken")
	microphonetest.Eventually(t, soon, "it gives up", func() bool {
		found, _ := find(broken)
		return found.State == genchat.ChatState_READY && found.Problem != nil && *found.Problem == "The AI is offline or has a problem."
	})
	if times := ai.TimesAsked.Load(); times != jobs.MaxTries {
		t.Errorf("asked %d times, want %d", times, jobs.MaxTries)
	}
	ai.Broken.Store(false)
	if _, problem := repository.AskAgain(ctx, db, broken.UUID, broken.UserUUID, nil); problem != nil {
		t.Error(problem)
	}
	microphonetest.Eventually(t, soon, "it works after trying again", isAnswered(broken, "You said: broken"))
	if _, problem := repository.AskAgain(ctx, db, broken.UUID, broken.UserUUID, nil); problem == nil {
		t.Error("tried again while there was no problem")
	}

	// Right away if it can't help
	ai.TimesAsked.Store(0)
	tooLong := add("too long")
	microphonetest.Eventually(t, soon, "it gives up right away", func() bool {
		found, _ := find(tooLong)
		return found.State == genchat.ChatState_READY && found.Problem != nil && *found.Problem == "This is too long for the AI."
	})
	if times := ai.TimesAsked.Load(); times != 1 {
		t.Errorf("asked %d times for something that is too long", times)
	}
}
