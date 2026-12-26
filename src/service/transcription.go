package service

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Max number of transcriptions in one response
const transcriptionsPageSize = 50

// SvcStartRecording starts recording in a room. The recorder notices it in the database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *transcription.DBTranscription: Nil if there was a problem
//   - *genutil.Problem: Safe to send to the client. Nil if it was started.
func SvcStartRecording(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *gentranscription.StartRecordingRequest) (*transcription.DBTranscription, *genutil.Problem) {
	roomUUID, problem := parseUUID(genutil.Field_ROOM_UUID, req.GetRoomUuid())
	if problem != nil {
		return nil, problem
	}
	unavailable := func(message string) *genutil.Problem {
		return &genutil.Problem{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: message, Field: new(genutil.Field_ROOM_UUID)}
	}

	dbRoom, problem := repository.FindRoomByUUID(ctx, db, roomUUID)
	if problem != nil {
		return nil, problem
	}
	if dbRoom.Microphone == nil {
		return nil, unavailable("This room doesn't have a microphone")
	}
	server, problem := repository.FindMicrophoneServerByUUID(ctx, db, dbRoom.Microphone.ServerUUID)
	if problem != nil {
		return nil, problem
	}
	if server == nil || !server.Online {
		return nil, unavailable("The microphone server of this room is offline")
	}
	if !slices.ContainsFunc(server.Microphones, func(m microphone.Microphone) bool { return m.UUID == dbRoom.Microphone.UUID }) {
		return nil, unavailable("The microphone of this room isn't plugged in")
	}
	active, problem := repository.GetActiveTranscriptions(ctx, db)
	if problem != nil {
		return nil, problem
	}
	isThisRoom := func(t transcription.DBTranscription) bool { return t.RoomUUID == roomUUID }
	// If it's this room, then that's the better problem
	if len(active) >= config.GetServerConfig().MaxRecordings && !slices.ContainsFunc(active, isThisRoom) {
		return nil, unavailable("Too many rooms are being recorded. Stop another one first.")
	}

	now := time.Now()
	started := transcription.DBTranscription{
		UUID:       uuid.New(),
		RoomName:   dbRoom.Name,
		RoomUUID:   dbRoom.UUID,
		Microphone: *dbRoom.Microphone,
		StartedBy:  transcription.User{UUID: dbUser.UUID, Name: dbUser.FirstName + " " + dbUser.LastName},
		Started:    now.Unix(),
		State:      gentranscription.RecordingState_RECORDING,
		ResumedMs:  new(now.UnixMilli()),
		Chunks:     []transcription.Chunk{},
	}
	if problem := repository.AddTranscription(ctx, db, started); problem != nil {
		return nil, problem
	}
	log.Info("User %s started recording in %s, transcription %s", dbUser.Username, started.RoomName, started.UUID)
	return &started, nil
}

// SvcChangeRecording pauses, resumes, or stops recording. The recorder notices it in the
// database.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request. Their privileges aren't checked here, the interceptor does that.
//   - transcriptionUUID: From the client
//   - state: What to change it to
//
// # Returns
//
//   - *transcription.DBTranscription: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if there were no problems.
func SvcChangeRecording(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, transcriptionUUID string, state gentranscription.RecordingState) (*transcription.DBTranscription, *genutil.Problem) {
	parsed, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, transcriptionUUID)
	if problem != nil {
		return nil, problem
	}
	current, changed, problem := repository.ChangeRecordingState(ctx, db, parsed, state, time.Now())
	if problem != nil {
		return nil, problem
	}
	if changed {
		log.Info("User %s changed the recording in %s to %s, transcription %s", dbUser.Username, current.RoomName, state, current.UUID)
	}
	return current, nil
}

// SvcGetTranscriptions gets the transcriptions that were started last, without their text.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - req: Request from the client
//
// # Returns
//
//   - *gentranscription.GetTranscriptionsResponse: Never nil. Problems are safe to send to the client.
func SvcGetTranscriptions(ctx context.Context, db *mongo.Database, req *gentranscription.GetTranscriptionsRequest) *gentranscription.GetTranscriptionsResponse {
	fail := func(problem *genutil.Problem) *gentranscription.GetTranscriptionsResponse {
		return &gentranscription.GetTranscriptionsResponse{Result: &gentranscription.GetTranscriptionsResponse_Problems{
			Problems: &genutil.ProblemList{Problems: []*genutil.Problem{problem}},
		}}
	}
	var before *transcription.DBTranscription
	if req.BeforeUuid != nil {
		beforeUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetBeforeUuid())
		if problem != nil {
			return fail(problem)
		}
		if before, problem = repository.FindTranscription(ctx, db, beforeUUID); problem != nil {
			return fail(problem)
		}
		if before == nil {
			return fail(repository.MakeTranscriptionNotFoundProblem())
		}
	}
	// One more, to know if there are older ones
	found, problem := repository.GetTranscriptions(ctx, db, before, transcriptionsPageSize+1)
	if problem != nil {
		return fail(problem)
	}
	list := &gentranscription.TranscriptionList{HasMore: len(found) > transcriptionsPageSize}
	for _, current := range found[:min(len(found), transcriptionsPageSize)] {
		list.Transcriptions = append(list.Transcriptions, current.ToProto())
	}
	return &gentranscription.GetTranscriptionsResponse{Result: &gentranscription.GetTranscriptionsResponse_Transcriptions{Transcriptions: list}}
}

// SvcWatchTranscription sends the text of a transcription, and then everything that is
// new. Ends the stream if the user is no longer at least STAFF. Blocks until the stream
// ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - drafts: Has what is being said right now
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - req: Request from the client
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchTranscription(ctx context.Context, db *mongo.Database, drafts *recorder.Recorder, dbUser *user.DBUser, hashedSessionToken string, req *gentranscription.WatchTranscriptionRequest, send func(*gentranscription.WatchTranscriptionResponse) error) error {
	transcriptionUUID, problem := parseUUID(genutil.Field_TRANSCRIPTION_UUID, req.GetTranscriptionUuid())
	if problem != nil {
		return status.Error(codes.InvalidArgument, "The UUID of the transcription isn't valid")
	}

	// Whatever ends first stops the rest, and is the reason the client gets
	watchCtx, stop := context.WithCancelCause(ctx)
	var sending sync.WaitGroup
	// Has the newest one that wasn't sent yet
	states := make(chan *gentranscription.Transcription, 1)
	started := false
	stop(watchWhileLoggedIn(watchCtx, db, dbUser, hashedSessionToken, func(current *gentranscription.Transcription) error {
		select {
		case <-states:
		default:
		}
		states <- current
		// It checks everything before the first time, so only send the text after that
		if !started {
			started = true
			sending.Go(func() { stop(sendTranscription(watchCtx, db, drafts, transcriptionUUID, states, send)) })
		}
		return nil
	}, func(ctx context.Context, current *user.DBUser) (*gentranscription.Transcription, error) {
		if !current.HasPrivileges(genuser.Privileges_STAFF) {
			return nil, status.Error(codes.PermissionDenied, "Only staff, doctors, and admins can do this")
		}
		found, problem := repository.FindTranscription(ctx, db, transcriptionUUID)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		if found == nil {
			return nil, status.Error(codes.NotFound, "Transcription not found")
		}
		return found.ToProto(), nil
	}, transcription.Collection))
	sending.Wait()

	if ctx.Err() != nil {
		// The client is gone
		return status.FromContextError(ctx.Err()).Err()
	}
	return context.Cause(watchCtx)
}

// sendTranscription sends the text, and sends what is new every time something changes.
//
// # Parameters
//
//   - ctx: Cancel it to stop
//   - db: DB Client
//   - drafts: Has what is being said right now
//   - transcriptionUUID:
//   - states: Gets the transcription every time it changes. Already has the first one.
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why it ended, safe to send to the client. Never nil.
func sendTranscription(ctx context.Context, db *mongo.Database, drafts *recorder.Recorder, transcriptionUUID uuid.UUID, states <-chan *gentranscription.Transcription, send func(*gentranscription.WatchTranscriptionResponse) error) error {
	current := <-states
	for sent := 0; ; {
		// Before the text, so we can't miss what is saved in between
		draft, changed := drafts.Draft(transcriptionUUID)
		chunks, problem := repository.GetChunks(ctx, db, transcriptionUUID, sent)
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if problem != nil {
			return status.Error(codes.Unavailable, problem.GetMessage())
		}

		response := &gentranscription.WatchTranscriptionResponse{Transcription: current, Draft: draft}
		for _, chunk := range chunks {
			response.NewChunks = append(response.NewChunks, chunk.ToProto())
			if draft != nil && chunk.TimeDiffMs >= draft.TimeDiffMs {
				// It was saved after we got the draft
				response.Draft = nil
			}
		}
		if err := send(response); err != nil {
			return err
		}
		sent += len(chunks)

		select {
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case current = <-states:
		case <-changed:
		}
	}
}
