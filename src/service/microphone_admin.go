package service

import (
	"context"
	"strings"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// SvcWatchMicrophoneServers sends every microphone server, and sends them again
// every time one changes. Ends the stream if the user is no longer an admin,
// because the interceptor only checks that when it starts. Blocks until the stream
// ends.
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
func SvcWatchMicrophoneServers(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, hashedSessionToken string, send func(*genmicrophone.WatchMicrophoneServersResponse) error) error {
	return watchWhileLoggedIn(ctx, db, dbUser, hashedSessionToken, send, func(ctx context.Context, current *user.DBUser) (*genmicrophone.WatchMicrophoneServersResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.PermissionDenied, "Only admins can do this")
		}
		servers, problem := repository.GetMicrophoneServers(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		response := &genmicrophone.WatchMicrophoneServersResponse{}
		for _, server := range servers {
			response.MicrophoneServers = append(response.MicrophoneServers, server.ToProto())
		}
		return response, nil
	}, microphone.Collection)
}

// SvcAddMicrophoneServer adds a new microphone server. Doesn't connect to it, the
// microphoneclient package does that as soon as it's in the database.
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
//   - *genmicrophone.AddMicrophoneServerResponse: Never nil. Problems are safe to send to the client.
func SvcAddMicrophoneServer(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genmicrophone.AddMicrophoneServerRequest) *genmicrophone.AddMicrophoneServerResponse {
	update, problems := makeMicrophoneServerUpdate(&req.Name, &req.Url)
	if problems != nil {
		return &genmicrophone.AddMicrophoneServerResponse{Result: &genmicrophone.AddMicrophoneServerResponse_Problems{Problems: problems}}
	}

	added := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: *update.Name, URL: *update.URL, Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(ctx, db, added); problem != nil {
		return &genmicrophone.AddMicrophoneServerResponse{Result: &genmicrophone.AddMicrophoneServerResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	log.Info("Admin %s added microphone server %s at %s", admin.Username, added.Name, added.URL)
	return &genmicrophone.AddMicrophoneServerResponse{Result: &genmicrophone.AddMicrophoneServerResponse_MicrophoneServer{MicrophoneServer: added.ToProto()}}
}

// SvcEditMicrophoneServer changes a microphone server. Only changes the fields that
// are in the request.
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
//   - *genmicrophone.EditMicrophoneServerResponse: Never nil. Problems are safe to send to the client.
func SvcEditMicrophoneServer(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genmicrophone.EditMicrophoneServerRequest) *genmicrophone.EditMicrophoneServerResponse {
	serverUUID, problem := parseUUID(genutil.Field_MICROPHONE_SERVER_UUID, req.GetMicrophoneServerUuid())
	if problem != nil {
		return &genmicrophone.EditMicrophoneServerResponse{Result: &genmicrophone.EditMicrophoneServerResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	update, problems := makeMicrophoneServerUpdate(req.Name, req.Url)
	if problems != nil {
		return &genmicrophone.EditMicrophoneServerResponse{Result: &genmicrophone.EditMicrophoneServerResponse_Problems{Problems: problems}}
	}

	updated, problem := repository.EditMicrophoneServer(ctx, db, serverUUID, update)
	if problem != nil {
		return &genmicrophone.EditMicrophoneServerResponse{Result: &genmicrophone.EditMicrophoneServerResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	log.Info("Admin %s changed microphone server %s at %s", admin.Username, updated.Name, updated.URL)
	return &genmicrophone.EditMicrophoneServerResponse{Result: &genmicrophone.EditMicrophoneServerResponse_MicrophoneServer{MicrophoneServer: updated.ToProto()}}
}

// SvcDeleteMicrophoneServer deletes a microphone server, and removes its microphones
// from the rooms that use them.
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
//   - *genmicrophone.DeleteMicrophoneServerResponse: Never nil. The problem is safe to send to the client.
func SvcDeleteMicrophoneServer(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genmicrophone.DeleteMicrophoneServerRequest) *genmicrophone.DeleteMicrophoneServerResponse {
	serverUUID, problem := parseUUID(genutil.Field_MICROPHONE_SERVER_UUID, req.GetMicrophoneServerUuid())
	if problem != nil {
		return &genmicrophone.DeleteMicrophoneServerResponse{Problem: problem}
	}
	// Finish it even if the client leaves, so it can't stop halfway
	ctx = context.WithoutCancel(ctx)

	// The rooms first, so an admin can try again if something goes wrong
	if problem := repository.RemoveMicrophonesFromRooms(ctx, db, serverUUID); problem != nil {
		return &genmicrophone.DeleteMicrophoneServerResponse{Problem: problem}
	}
	deleted, problem := repository.DeleteMicrophoneServer(ctx, db, serverUUID)
	if problem != nil {
		return &genmicrophone.DeleteMicrophoneServerResponse{Problem: problem}
	}
	// Again, for rooms that got one of its microphones in the meantime. Ones that are
	// saved after this check it themselves, see removeDeletedMicrophone.
	if problem := repository.RemoveMicrophonesFromRooms(ctx, db, serverUUID); problem != nil {
		return &genmicrophone.DeleteMicrophoneServerResponse{Problem: problem}
	}
	log.Info("Admin %s deleted microphone server %s", admin.Username, deleted.Name)
	return &genmicrophone.DeleteMicrophoneServerResponse{}
}

// SvcUpdateMicrophoneSettings asks a microphone server to change the settings of one of
// its microphones. It checks and saves them itself, and sends them back to us like any
// other change to its microphones, so this doesn't change the database.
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
//   - *genmicrophone.UpdateMicrophoneSettingsResponse: Never nil. Problems are safe to send to the client.
func SvcUpdateMicrophoneSettings(ctx context.Context, db *mongo.Database, admin *user.DBUser, req *genmicrophone.UpdateMicrophoneSettingsRequest) *genmicrophone.UpdateMicrophoneSettingsResponse {
	fail := func(problems ...*genutil.Problem) *genmicrophone.UpdateMicrophoneSettingsResponse {
		return &genmicrophone.UpdateMicrophoneSettingsResponse{Result: &genmicrophone.UpdateMicrophoneSettingsResponse_Problems{Problems: &genutil.ProblemList{Problems: problems}}}
	}
	var problems []*genutil.Problem
	serverUUID, problem := parseUUID(genutil.Field_MICROPHONE_SERVER_UUID, req.GetMicrophoneServerUuid())
	if problem != nil {
		problems = append(problems, problem)
	}
	microphoneUUID, problem := parseUUID(genutil.Field_MICROPHONE_UUID, req.GetMicrophoneUuid())
	if problem != nil {
		problems = append(problems, problem)
	}
	if len(problems) > 0 {
		return fail(problems...)
	}
	server, problem := repository.FindMicrophoneServerByUUID(ctx, db, serverUUID)
	if problem != nil {
		return fail(problem)
	}
	if server == nil {
		return fail(&genutil.Problem{
			ProblemType: genutil.ProblemType_NOT_FOUND,
			Message:     "Microphone server not found",
			Field:       new(genutil.Field_MICROPHONE_SERVER_UUID),
		})
	}

	// The pointers, because a field that isn't sent is different from 0
	response, err := microphoneclient.UpdateMicrophoneSettings(ctx, server.URL, &genbackend.UpdateMicrophoneSettingsRequest{
		MicrophoneUuid: microphoneUUID.String(),
		GainDb:         req.GainDb,
		HighPassHz:     req.HighPassHz,
		LowPassHz:      req.LowPassHz,
	})
	if err != nil {
		return fail(&genutil.Problem{
			ProblemType: genutil.ProblemType_UNAVAILABLE,
			Message:     status.Convert(err).Message(),
			Field:       new(genutil.Field_MICROPHONE_SERVER_UUID),
		})
	}
	if problems := response.GetProblems(); problems != nil {
		return &genmicrophone.UpdateMicrophoneSettingsResponse{Result: &genmicrophone.UpdateMicrophoneSettingsResponse_Problems{Problems: problems}}
	}
	log.Info("Admin %s changed the settings of microphone %s of %s at %s", admin.Username, microphoneUUID, server.Name, server.URL)
	return &genmicrophone.UpdateMicrophoneSettingsResponse{Result: &genmicrophone.UpdateMicrophoneSettingsResponse_Microphone{Microphone: response.GetMicrophone()}}
}

// makeMicrophoneServerUpdate makes a valid update from the fields of a request.
//
// # Parameters
//
//   - name: Nil if it stays the same
//   - url: Nil if it stays the same
//
// # Returns
//
//   - microphone.Update:
//   - *genutil.ProblemList: Everything that is wrong with the fields. Nil if there were no problems.
func makeMicrophoneServerUpdate(name, url *string) (microphone.Update, *genutil.ProblemList) {
	var update microphone.Update
	if name != nil {
		update.Name = new(strings.TrimSpace(*name))
	}
	problems := update.GetProblems(config.GetServerConfig())
	if url != nil {
		normalized, problem := microphone.NormalizeURL(*url)
		if problem != nil {
			problems = append(problems, problem)
		}
		update.URL = &normalized
	}
	if len(problems) > 0 {
		return microphone.Update{}, &genutil.ProblemList{Problems: problems}
	}
	return update, nil
}
