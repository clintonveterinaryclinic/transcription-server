package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/answerer"
	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Max number of chats in one response
const chatsPageSize = 50

// Characters in the title of a chat
const chatTitleLen = 80

// SvcStartChat starts a chat about a transcription. The answerer notices it in the
// database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - recordings: Knows if all of the text is saved
//   - dbUser: The user who made the request, and gets the chat. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *chat.DBChat: Nil if there was a problem
//   - *genutil.Problem: Safe to send to the client. Nil if it was started.
func SvcStartChat(ctx context.Context, db *mongo.Database, recordings *recorder.Recorder, dbUser *user.DBUser, req *genchat.StartChatRequest) (*chat.DBChat, *genutil.Problem) {
	transcriptionUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetTranscriptionUuid())
	if problem != nil {
		return nil, problem
	}
	message, problem := makeMessage(req.GetText())
	if problem != nil {
		return nil, problem
	}
	about, said, problem := findFinished(ctx, db, recordings, transcriptionUUID)
	if problem != nil {
		return nil, problem
	}

	started := chat.DBChat{
		UUID:              uuid.New(),
		UserUUID:          dbUser.UUID,
		Username:          dbUser.Username,
		TranscriptionUUID: about.UUID,
		RoomName:          about.RoomName,
		Title:             makeTitle(message.Text),
		Created:           message.Time,
		Updated:           message.Time,
		State:             genchat.ChatState_ANSWERING,
		Turn:              1,
		Chunks:            []chat.Chunk{{Actor: genchat.Actor_CONTEXT, Text: describeTranscription(about, said), Time: message.Time}},
	}
	if dbUser.LLMContext != "" {
		started.Chunks = append(started.Chunks, chat.Chunk{
			Actor: genchat.Actor_CONTEXT, Text: "What the user wrote about themselves:\n\n" + dbUser.LLMContext, Time: message.Time,
		})
	}
	started.Chunks = append(started.Chunks, *message)
	if problem := repository.AddChat(ctx, db, started); problem != nil {
		return nil, problem
	}
	log.Info("User %s started chat %s about transcription %s", dbUser.Username, started.UUID, about.UUID)
	return &started, nil
}

// findFinished gets a transcription that is stopped, and everything that was said in it.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - recordings: Knows if all of the text is saved
//   - transcriptionUUID:
//
// # Returns
//
//   - *transcription.DBTranscription: Nil if there was a problem
//   - []transcription.Chunk: Never empty if there were no problems
//   - *genutil.Problem: Safe to send to the client, also if it isn't finished. Nil if there were no problems.
func findFinished(ctx context.Context, db *mongo.Database, recordings *recorder.Recorder, transcriptionUUID uuid.UUID) (*transcription.DBTranscription, []transcription.Chunk, *genutil.Problem) {
	unavailable := func(message string) *genutil.Problem {
		return &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: message, Field: new(genutil.Field_TRANSCRIPTION_UUID)}
	}
	about, problem := repository.FindTranscription(ctx, db, transcriptionUUID)
	if problem != nil {
		return nil, nil, problem
	}
	if about == nil {
		return nil, nil, repository.MakeTranscriptionNotFoundProblem()
	}
	if about.State != gentranscription.RecordingState_STOPPED {
		return nil, nil, unavailable("Stop the recording first")
	}
	// Before getting the text, so we can't miss the last of it
	if !recordings.IsFinished(transcriptionUUID) {
		return nil, nil, unavailable("The last text is still being transcribed. Try again in a few seconds.")
	}
	said, problem := repository.GetChunks(ctx, db, transcriptionUUID, 0)
	if problem != nil {
		return nil, nil, problem
	}
	if len(said) == 0 {
		return nil, nil, unavailable("Nothing was said in this transcription")
	}
	return about, said, nil
}

// makeMessage checks a message from the user
func makeMessage(text string) (*chat.Chunk, *genutil.Problem) {
	text = strings.TrimSpace(text)
	if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_TEXT, text, config.GetServerConfig().ChatMessageMaxLen, 1, true); problem != nil {
		return nil, problem
	}
	return &chat.Chunk{Actor: genchat.Actor_USER, Text: text, Time: time.Now().Unix()}, nil
}

// makeTitle is the start of a message, on one line
func makeTitle(message string) string {
	title := []rune(strings.Join(strings.Fields(message), " "))
	if len(title) <= chatTitleLen {
		return string(title)
	}
	return strings.TrimSpace(string(title[:chatTitleLen-1])) + "…"
}

// describeTranscription is what the AI gets to know about a transcription: the room, when
// it was, and everything that was said with the time since the start
func describeTranscription(about *transcription.DBTranscription, said []transcription.Chunk) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Transcription of what was said in the room %q, started at %s. Every line has the minutes and seconds since the start.\n",
		about.RoomName, time.Unix(about.Started, 0).Format("2006-01-02 15:04 MST"))
	for _, chunk := range transcription.InOrder(said) {
		seconds := chunk.TimeDiffMs / 1000
		fmt.Fprintf(&text, "\n%d:%02d %s", seconds/60, seconds%60, chunk.Text)
	}
	return text.String()
}

// SvcSendMessage adds a message to a chat of the user who made the request. The answerer
// notices it in the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *chat.DBChat: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcSendMessage(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genchat.SendMessageRequest) (*chat.DBChat, *genutil.Problem) {
	chatUUID, problem := parseUUID(genutil.Field_CHAT_UUID, req.GetChatUuid())
	if problem != nil {
		return nil, problem
	}
	message, problem := makeMessage(req.GetText())
	if problem != nil {
		return nil, problem
	}
	return repository.AskAgain(ctx, db, chatUUID, dbUser.UUID, message)
}

// SvcRetryAnswer asks for an answer again after the answerer gave up, in a chat of the
// user who made the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *chat.DBChat: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcRetryAnswer(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genchat.RetryAnswerRequest) (*chat.DBChat, *genutil.Problem) {
	chatUUID, problem := parseUUID(genutil.Field_CHAT_UUID, req.GetChatUuid())
	if problem != nil {
		return nil, problem
	}
	return repository.AskAgain(ctx, db, chatUUID, dbUser.UUID, nil)
}

// SvcGetChats gets the chats that changed last, without their text. Only the ones of the
// user who made the request, unless they are an admin who wants all of them.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *genchat.GetChatsResponse: Never nil. Problems are safe to send to the client.
func SvcGetChats(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genchat.GetChatsRequest) *genchat.GetChatsResponse {
	fail := func(problem *genutil.Problem) *genchat.GetChatsResponse {
		return &genchat.GetChatsResponse{Result: &genchat.GetChatsResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	filter := repository.ChatFilter{}
	if !req.GetEveryone() || !dbUser.HasPrivileges(genuser.Privileges_ADMIN) {
		filter.Owner = &dbUser.UUID
	}
	if req.TranscriptionUuid != nil {
		transcriptionUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetTranscriptionUuid())
		if problem != nil {
			return fail(problem)
		}
		filter.Transcription = &transcriptionUUID
	}
	if req.After != nil {
		chatUUID, problem := parseUUID(genutil.Field_CHAT_UUID, req.GetAfter().GetUuid())
		if problem != nil {
			return fail(problem)
		}
		filter.After = &repository.ChatPosition{Updated: req.GetAfter().GetUpdated(), UUID: chatUUID}
	}
	// One more, to know if there are older ones
	found, problem := repository.GetChats(ctx, db, filter, chatsPageSize+1)
	if problem != nil {
		return fail(problem)
	}
	list := &genchat.ChatList{HasMore: len(found) > chatsPageSize}
	for _, current := range found[:min(len(found), chatsPageSize)] {
		list.Chats = append(list.Chats, current.ToProto())
	}
	return &genchat.GetChatsResponse{Result: &genchat.GetChatsResponse_Chats{Chats: list}}
}

// SvcWatchChat sends a chat, and then everything that is new. Ends the stream if the user
// can't see it anymore. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - answers: Has the answer that is being written
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - req: Request from the client
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchChat(ctx context.Context, db *mongo.Database, answers *answerer.Answerer, dbUser *user.DBUser, hashedSessionToken string, req *genchat.WatchChatRequest, send func(*genchat.WatchChatResponse) error) error {
	chatUUID, problem := parseUUID(genutil.Field_CHAT_UUID, req.GetChatUuid())
	if problem != nil {
		return status.Error(codes.InvalidArgument, "The UUID of the chat isn't valid")
	}
	return watchText(ctx, db, dbUser, hashedSessionToken, chat.Collection, func(ctx context.Context, current *user.DBUser) (*genchat.Chat, error) {
		if !current.HasPrivileges(genuser.Privileges_STAFF) {
			return nil, status.Error(codes.PermissionDenied, "Only staff, doctors, and admins can do this")
		}
		found, problem := repository.FindChat(ctx, db, chatUUID)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		if found == nil || found.UserUUID != current.UUID && !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.NotFound, "Chat not found")
		}
		return found.ToProto(), nil
	}, func(ctx context.Context, current *genchat.Chat, sent int) (int, <-chan struct{}, error) {
		// Before the text, so we can't miss what is saved in between
		draft, changed := answers.Draft(chatUUID)
		chunks, problem := repository.GetChatChunks(ctx, db, chatUUID, sent)
		if problem != nil {
			return 0, nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		response := &genchat.WatchChatResponse{Chat: current}
		// If there is something new, then it can be the answer that we have the draft of
		if draft != "" && len(chunks) == 0 && current.State == genchat.ChatState_ANSWERING {
			response.Draft = &draft
		}
		for _, chunk := range chunks {
			response.NewChunks = append(response.NewChunks, chunk.ToProto())
		}
		return len(chunks), changed, send(response)
	})
}
