package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/aitest"
	"github.com/clintonveterinaryclinic/transcription-server/src/answerer"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestChats checks starting a chat, what the AI gets to know, who can see it, and
// watching it until there is an answer
//
// # Parameters
//
//   - t:
func TestChats(t *testing.T) {
	db := mongotest.NewDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	transcription.ApplyIndexes(ctx, db)
	chat.ApplyIndexes(ctx, db)
	recordings, answers := recorder.New(db, ""), answerer.New(db, aitest.Start(t).URL)
	runCtx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { answers.Run(runCtx); close(ended) }()
	defer func() { stop(); <-ended }()

	change := func(changed *user.DBUser, set bson.M) *user.DBUser {
		t.Helper()
		if _, err := db.Collection(user.Collection).UpdateByID(ctx, changed.UUID, bson.M{"$set": set}); err != nil {
			t.Fatal(err)
		}
		found, problem := repository.FindUserByUUID(ctx, db, changed.UUID)
		if problem != nil {
			t.Fatal(problem)
		}
		return found
	}
	check := func(name string, problem *genutil.Problem, field genutil.Field, message string) {
		t.Helper()
		if !strings.Contains(problem.GetMessage(), message) || (problem == nil) != (message == "") || problem.GetField() != field {
			t.Errorf("%s: got %v, want %q", name, problem, message)
		}
	}
	owner := change(addListener(t, db, time.Minute), bson.M{"privileges": genuser.Privileges_STAFF})
	other := change(addListener(t, db, time.Minute), bson.M{"privileges": genuser.Privileges_DOCTOR})
	admin := change(addListener(t, db, time.Minute), bson.M{"privileges": genuser.Privileges_ADMIN})

	// The LLM context is only for themselves
	if problems := SvcUpdateMyDetails(ctx, db, owner.UUID, &genuser.UpdateMyDetailsRequest{LlmContext: new(strings.Repeat("a", 2001))}).GetProblems(); len(problems.GetProblems()) != 1 || problems.Problems[0].GetField() != genutil.Field_LLM_CONTEXT {
		t.Errorf("long LLM context: %v", problems)
	}
	if problems := SvcUpdateMyDetails(ctx, db, owner.UUID, &genuser.UpdateMyDetailsRequest{LlmContext: new(" I like short notes \n")}).GetProblems(); problems != nil {
		t.Fatal(problems)
	}
	owner = change(owner, bson.M{})
	SvcWatchMyDetails(ctx, db, owner, withToken, func(response *genuser.WatchMyDetailsResponse) error {
		if response.LlmContext != "I like short notes" {
			t.Errorf("the LLM context is %q", response.LlmContext)
		}
		return status.Error(codes.Canceled, "")
	})

	addTranscription := func(state gentranscription.RecordingState, chunks ...transcription.Chunk) string {
		added := transcription.DBTranscription{UUID: uuid.New(), RoomUUID: uuid.New(), RoomName: "Exam 1", State: state, Chunks: append([]transcription.Chunk{}, chunks...)}
		if problem := repository.AddTranscription(ctx, db, added); problem != nil {
			t.Fatal(problem)
		}
		return added.UUID.String()
	}
	start := func(transcriptionUUID, text string) (*chat.DBChat, *genutil.Problem) {
		return SvcStartChat(ctx, db, recordings, owner, &genchat.StartChatRequest{TranscriptionUuid: transcriptionUUID, Text: text})
	}
	said := addTranscription(stopped, transcription.Chunk{TimeDiffMs: 65_000, Text: "later"}, transcription.Chunk{TimeDiffMs: 1_900, Text: "first"})
	_, problem := start("x", "hi")
	check("invalid UUID", problem, genutil.Field_TRANSCRIPTION_UUID, "UUID")
	_, problem = start(said, " \n")
	check("blank", problem, genutil.Field_TEXT, "Required")
	_, problem = start(said, strings.Repeat("a", 4001))
	check("too long", problem, genutil.Field_TEXT, "at most 4000")
	_, problem = start(uuid.NewString(), "hi")
	check("no transcription", problem, genutil.Field_TRANSCRIPTION_UUID, "not found")
	_, problem = start(addTranscription(paused), "hi")
	check("paused", problem, genutil.Field_TRANSCRIPTION_UUID, "Stop the recording first")
	_, problem = start(addTranscription(stopped), "hi")
	check("empty", problem, genutil.Field_TRANSCRIPTION_UUID, "Nothing was said")

	started, problem := start(said, "  What did\nthey say? ")
	check("start", problem, genutil.Field_NO_FIELD, "")
	if started.Title != "What did they say?" || started.RoomName != "Exam 1" || started.Username != owner.Username || len(started.Chunks) != 3 {
		t.Fatalf("started %+v", started)
	}
	if context := started.Chunks[0].Text; !strings.HasSuffix(context, "\n\n0:01 first\n1:05 later") || !strings.Contains(context, "Exam 1") {
		t.Errorf("the AI knows %q", context)
	}
	if context := started.Chunks[1].Text; !strings.Contains(context, "I like short notes") {
		t.Errorf("the AI knows this about the user: %q", context)
	}
	chatUUID := started.UUID.String()

	watch := func(watcher *user.DBUser, id string, receive func(*genchat.WatchChatResponse) error) error {
		return SvcWatchChat(ctx, db, answers, watcher, withToken, &genchat.WatchChatRequest{ChatUuid: id}, receive)
	}
	cancelled := status.Error(codes.Canceled, "")
	var text []string
	err := watch(owner, chatUUID, func(response *genchat.WatchChatResponse) error {
		for _, chunk := range response.NewChunks {
			text = append(text, chunk.Actor.String()+" "+chunk.Text)
		}
		if response.Chat.State != genchat.ChatState_READY {
			return nil
		}
		if len(text) == 4 {
			if _, problem := SvcSendMessage(ctx, db, owner, &genchat.SendMessageRequest{ChatUuid: chatUUID, Text: "Thanks"}); problem != nil {
				t.Error(problem)
			}
		}
		if len(text) == 6 {
			change(owner, bson.M{"privileges": genuser.Privileges_GUEST})
		}
		return nil
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("ended with %v", err)
	}
	if want := []string{"USER What did\nthey say?", "AI You said: What did\nthey say?", "USER Thanks", "AI You said: Thanks"}; strings.Join(text[2:], "|") != strings.Join(want, "|") {
		t.Errorf("got %q", text)
	}
	owner = change(owner, bson.M{"privileges": genuser.Privileges_STAFF})

	// Only the owner and admins can see it, and only the owner can use it
	stopWatching := func(*genchat.WatchChatResponse) error { return cancelled }
	for name, test := range map[string]struct {
		watcher *user.DBUser
		id      string
		want    codes.Code
	}{
		"invalid": {owner, "x", codes.InvalidArgument}, "missing": {owner, uuid.NewString(), codes.NotFound}, "owner": {owner, chatUUID, codes.Canceled},
		"other": {other, chatUUID, codes.NotFound}, "admin": {admin, chatUUID, codes.Canceled},
	} {
		if err := watch(test.watcher, test.id, stopWatching); status.Code(err) != test.want {
			t.Errorf("watching as %s ended with %v, want %s", name, err, test.want)
		}
	}
	for _, notOwner := range []*user.DBUser{other, admin} {
		_, problem = SvcSendMessage(ctx, db, notOwner, &genchat.SendMessageRequest{ChatUuid: chatUUID, Text: "hi"})
		check("send as someone else", problem, genutil.Field_CHAT_UUID, "Chat not found")
		_, problem = SvcRetryAnswer(ctx, db, notOwner, &genchat.RetryAnswerRequest{ChatUuid: chatUUID})
		check("retry as someone else", problem, genutil.Field_CHAT_UUID, "Chat not found")
	}

	// Pages
	for number := range chatsPageSize {
		old := chat.DBChat{UUID: uuid.New(), UserUUID: owner.UUID, State: genchat.ChatState_READY, Updated: int64(number / 3), Chunks: []chat.Chunk{}}
		if problem := repository.AddChat(ctx, db, old); problem != nil {
			t.Fatal(problem)
		}
	}
	page := func(asker *user.DBUser, req *genchat.GetChatsRequest) *genchat.ChatList {
		t.Helper()
		response := SvcGetChats(ctx, db, asker, req)
		if response.GetProblems() != nil {
			t.Fatal(response.GetProblems())
		}
		return response.GetChats()
	}
	newest := page(owner, &genchat.GetChatsRequest{})
	last := newest.Chats[len(newest.Chats)-1]
	oldest := page(owner, &genchat.GetChatsRequest{After: &genchat.ChatPosition{Updated: last.Updated, Uuid: last.Uuid}})
	seen := map[string]bool{}
	for _, current := range append(newest.Chats, oldest.Chats...) {
		seen[current.Uuid] = true
	}
	if newest.Chats[0].Uuid != chatUUID || !newest.HasMore || oldest.HasMore || len(seen) != chatsPageSize+1 {
		t.Errorf("got %d and %d, %d different ones", len(newest.Chats), len(oldest.Chats), len(seen))
	}
	for name, test := range map[string]struct {
		asker *user.DBUser
		req   *genchat.GetChatsRequest
		want  int
	}{
		"about a transcription": {owner, &genchat.GetChatsRequest{TranscriptionUuid: &said}, 1},
		"other":                 {other, &genchat.GetChatsRequest{Everyone: true}, 0},
		"admin":                 {admin, &genchat.GetChatsRequest{}, 0},
		"everyone":              {admin, &genchat.GetChatsRequest{Everyone: true, TranscriptionUuid: &said}, 1},
	} {
		if got := len(page(test.asker, test.req).Chats); got != test.want {
			t.Errorf("%s: got %d chats, want %d", name, got, test.want)
		}
	}
}

// TestMakeTitle
//
// # Parameters
//
//   - t:
func TestMakeTitle(t *testing.T) {
	if got := makeTitle(strings.Repeat("é", 81)); got != strings.Repeat("é", 79)+"…" {
		t.Errorf("got %q", got)
	}
	if got := makeTitle(strings.Repeat("é", 80)); got != strings.Repeat("é", 80) {
		t.Errorf("got %q", got)
	}
}
