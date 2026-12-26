package service

import (
	"context"
	"slices"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcWatchRooms sends every room, with its last transcription. Sends them again every
// time one changes.
// Ends the stream if the user is no longer at least STAFF, because the interceptor
// only checks that when it starts. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - hashedSessionToken: Hash of the session token the request was made with
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchRooms(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*genroom.WatchRoomsResponse) error) error {
	return watchWhileLoggedIn(ctx, db, dbUser, hashedSessionToken, send, func(ctx context.Context, current *user.DBUser) (*genroom.WatchRoomsResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_STAFF) {
			return nil, status.Error(codes.PermissionDenied, "Only staff, doctors, and admins can do this")
		}
		rooms, problem := repository.GetRooms(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		last, problem := repository.GetLastTranscriptions(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		response := &genroom.WatchRoomsResponse{}
		for _, dbRoom := range rooms {
			converted := dbRoom.ToProto()
			if current, exists := last[dbRoom.UUID]; exists {
				converted.Transcription = current.ToProto()
			}
			response.Rooms = append(response.Rooms, converted)
		}
		return response, nil
	}, room.Collection, transcription.Collection)
}

// SvcAddRoom adds a new room.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genroom.AddRoomResponse: Never nil. Problems are safe to send to the client.
func SvcAddRoom(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genroom.AddRoomRequest) *genroom.AddRoomResponse {
	update, problems := makeRoomUpdate(ctx, db, &req.Name, req.GetMicrophone())
	if problems != nil {
		return &genroom.AddRoomResponse{Result: &genroom.AddRoomResponse_Problems{Problems: problems}}
	}

	added := room.DBRoom{UUID: uuid.New(), Name: *update.Name, Microphone: update.Microphone}
	if problem := repository.AddRoom(ctx, db, added); problem != nil {
		return &genroom.AddRoomResponse{Result: &genroom.AddRoomResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	removeDeletedMicrophone(ctx, db, &added)
	log.Info("Admin %s added room %s", admin.Username, added.Name)
	return &genroom.AddRoomResponse{Result: &genroom.AddRoomResponse_Room{Room: added.ToProto()}}
}

// SvcEditRoom changes a room. Only changes the fields that are in the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genroom.EditRoomResponse: Never nil. Problems are safe to send to the client.
func SvcEditRoom(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genroom.EditRoomRequest) *genroom.EditRoomResponse {
	roomUUID, problem := parseUUID(genutil.Field_ROOM_UUID, req.GetRoomUuid())
	if problem != nil {
		return &genroom.EditRoomResponse{Result: &genroom.EditRoomResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	update, problems := makeRoomUpdate(ctx, db, req.Name, req.GetMicrophone())
	if problems != nil {
		return &genroom.EditRoomResponse{Result: &genroom.EditRoomResponse_Problems{Problems: problems}}
	}

	updated, problem := repository.EditRoom(ctx, db, roomUUID, update)
	if problem != nil {
		return &genroom.EditRoomResponse{Result: &genroom.EditRoomResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	if update.Microphone != nil {
		removeDeletedMicrophone(ctx, db, updated)
	}
	log.Info("Admin %s changed room %s", admin.Username, updated.Name)
	return &genroom.EditRoomResponse{Result: &genroom.EditRoomResponse_Room{Room: updated.ToProto()}}
}

// SvcDeleteRoom deletes a room.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - admin: The admin who made the request. Their privileges aren't checked here, the interceptor does that.
//   - req: Request from the client
//
// # Returns
//
//   - *genroom.DeleteRoomResponse: Never nil. The problem is safe to send to the client.
func SvcDeleteRoom(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genroom.DeleteRoomRequest) *genroom.DeleteRoomResponse {
	roomUUID, problem := parseUUID(genutil.Field_ROOM_UUID, req.GetRoomUuid())
	if problem != nil {
		return &genroom.DeleteRoomResponse{Problem: problem}
	}
	active, problem := repository.GetActiveTranscriptions(ctx, db)
	if problem != nil {
		return &genroom.DeleteRoomResponse{Problem: problem}
	}
	if slices.ContainsFunc(active, func(t transcription.DBTranscription) bool { return t.RoomUUID == roomUUID }) {
		// Nobody could stop it anymore
		return &genroom.DeleteRoomResponse{Problem: &genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     "This room is being recorded. Stop that first.",
			Field:       new(genutil.Field_ROOM_UUID),
		}}
	}
	deleted, problem := repository.DeleteRoom(ctx, db, roomUUID)
	if problem != nil {
		return &genroom.DeleteRoomResponse{Problem: problem}
	}
	log.Info("Admin %s deleted room %s", admin.Username, deleted.Name)
	return &genroom.DeleteRoomResponse{}
}

// removeDeletedMicrophone removes the microphone of a room that was just saved, if
// its microphone server was deleted in the meantime. SvcDeleteMicrophoneServer
// can't do that for a room that wasn't saved yet.
func removeDeletedMicrophone(ctx context.Context, db *mongo.Database, saved *room.DBRoom) {
	if saved.Microphone == nil {
		return
	}
	// Also if the client left, otherwise nothing would remove it later
	ctx = context.WithoutCancel(ctx)

	// Problems are already logged, and the room itself was saved
	server, problem := repository.FindMicrophoneServerByUUID(ctx, db, saved.Microphone.ServerUUID)
	if problem != nil || server != nil {
		return
	}
	if repository.RemoveMicrophonesFromRooms(ctx, db, saved.Microphone.ServerUUID) == nil {
		saved.Microphone = nil
	}
}

// makeRoomUpdate makes a valid update from the fields of a request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - name: Nil if it stays the same
//   - mic: Nil if it stays the same, and an empty one removes it
//
// # Returns
//
//   - room.Update:
//   - *genutil.ProblemList: Everything that is wrong with the fields. Nil if there were no problems.
func makeRoomUpdate(ctx context.Context, db *mongo.Database, name *string, mic *genroom.RoomMicrophone) (room.Update, *genutil.ProblemList) {
	update := room.Update{ChangeMicrophone: mic != nil}
	if name != nil {
		update.Name = new(strings.TrimSpace(*name))
	}
	problems := update.GetProblems(config.GetServerConfig())

	if mic.GetMicrophoneServerUuid() != "" || mic.GetMicrophoneUuid() != "" {
		found, micProblems := findRoomMicrophone(ctx, db, mic)
		update.Microphone = found
		problems = append(problems, micProblems...)
	}
	if len(problems) > 0 {
		return room.Update{}, &genutil.ProblemList{Problems: problems}
	}
	return update, nil
}

// findRoomMicrophone checks that a microphone exists, and is plugged in as far as
// we know.
func findRoomMicrophone(ctx context.Context, db *mongo.Database, mic *genroom.RoomMicrophone) (*room.Microphone, []*genutil.Problem) {
	var problems []*genutil.Problem
	serverUUID, problem := parseUUID(genutil.Field_MICROPHONE_SERVER_UUID, mic.GetMicrophoneServerUuid())
	if problem != nil {
		problems = append(problems, problem)
	}
	micUUID, problem := parseUUID(genutil.Field_MICROPHONE_UUID, mic.GetMicrophoneUuid())
	if problem != nil {
		problems = append(problems, problem)
	}
	if len(problems) > 0 {
		return nil, problems
	}

	server, problem := repository.FindMicrophoneServerByUUID(ctx, db, serverUUID)
	if problem != nil {
		return nil, []*genutil.Problem{problem}
	}
	if server == nil {
		return nil, []*genutil.Problem{{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Microphone server not found",
			Field:       new(genutil.Field_MICROPHONE_SERVER_UUID),
		}}
	}
	if !slices.ContainsFunc(server.Microphones, func(m microphone.Microphone) bool { return m.UUID == micUUID }) {
		return nil, []*genutil.Problem{{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Microphone not found. Check that it's plugged in.",
			Field:       new(genutil.Field_MICROPHONE_UUID),
		}}
	}
	return &room.Microphone{ServerUUID: serverUUID, UUID: micUUID}, nil
}
