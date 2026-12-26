package service

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// addListener saves an admin who is logged in with the session token "token"
func addListener(t *testing.T, db *mongo.Database, sessionLength time.Duration) *user.DBUser {
	t.Helper()
	session := user.Session{UUID: uuid.New(), HashedSessionToken: "token", Expiration: time.Now().Add(sessionLength).Unix()}
	id := uuid.New()
	admin := user.DBUser{UUID: id, Username: "u" + id.String()[:8], State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_ADMIN), Sessions: []user.Session{session}}
	if problems := repository.RegisterUser(t.Context(), db, admin); problems != nil {
		t.Fatal(problems)
	}
	return &admin
}

// addFakeServer saves a fake microphone server
func addFakeServer(t *testing.T, db *mongo.Database, fake *microphonetest.Server) microphone.DBMicrophoneServer {
	t.Helper()
	server := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: fake.URL, Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(t.Context(), db, server); problem != nil {
		t.Fatal(problem)
	}
	return server
}

// checkNothingLeft fails the test if something is still listening, on either side
func checkNothingLeft(t *testing.T, fake *microphonetest.Server) {
	t.Helper()
	microphonetest.Eventually(t, 2*time.Second, "the microphone server isn't used anymore", func() bool {
		return fake.Streams.Load() == 0 && fake.Connections.Load() == 0
	})
	stacks := make([]byte, 1<<20)
	microphonetest.Eventually(t, 2*time.Second, "every goroutine stopped", func() bool {
		all := string(stacks[:runtime.Stack(stacks, true)])
		return !strings.Contains(all, "service.sendWaitingAudio") && !strings.Contains(all, "microphoneclient.")
	})
}

// TestStreamAudio checks that audio arrives unchanged, and everything that ends it
//
// # Parameters
//
//   - t:
func TestStreamAudio(t *testing.T) {
	db := mongotest.NewDB(t)
	set := func(ctx context.Context, collection string, id uuid.UUID, field string, value any) {
		if _, err := db.Collection(collection).UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{field: value}}); err != nil {
			t.Error(err)
		}
	}
	type during struct {
		admin  *user.DBUser
		server microphone.DBMicrophoneServer
		unplug func()
		leave  context.CancelFunc
	}
	for name, test := range map[string]struct {
		end     func(context.Context, during)
		want    codes.Code
		message string
		session time.Duration
	}{
		"logged out": {end: func(ctx context.Context, d during) { set(ctx, user.Collection, d.admin.UUID, "sessions", bson.A{}) },
			want: codes.Unauthenticated, message: "Not logged in"},
		"session expired": {end: func(context.Context, during) {}, session: 3 * time.Second,
			want: codes.Unauthenticated, message: "Not logged in"},
		"disabled": {end: func(ctx context.Context, d during) {
			set(ctx, user.Collection, d.admin.UUID, "state", genuser.State_DISABLED)
		}, want: codes.Unauthenticated, message: "Not logged in"},
		"not an admin anymore": {end: func(ctx context.Context, d during) {
			set(ctx, user.Collection, d.admin.UUID, "privileges", genuser.Privileges_DOCTOR)
		}, want: codes.PermissionDenied, message: "Only admins"},
		"deleted": {end: func(ctx context.Context, d during) { repository.DeleteMicrophoneServer(ctx, db, d.server.UUID) },
			want: codes.NotFound, message: "was deleted"},
		"another URL": {end: func(ctx context.Context, d during) {
			set(ctx, microphone.Collection, d.server.UUID, "url", "http://10.0.0.1")
		}, want: codes.Unavailable, message: "URL"},
		"unplugged": {end: func(_ context.Context, d during) { d.unplug() },
			want: codes.Unavailable, message: "may be unplugged"},
		"client left": {end: func(_ context.Context, d during) { d.leave() },
			want: codes.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			unplugged := make(chan struct{})
			micUUID, audio := uuid.New(), microphonetest.StreamChunks(20*time.Millisecond)
			fake := microphonetest.Start(t, func(req *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
				if req.MicrophoneUuid != micUUID.String() {
					t.Errorf("listens to %s", req.MicrophoneUuid)
				}
				ended := make(chan error, 1)
				go func() { ended <- audio(req, stream) }()
				select {
				case err := <-ended:
					return err
				case <-unplugged:
					return status.Error(codes.Unavailable, "secret")
				}
			}, nil)

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if test.session == 0 {
				test.session = time.Minute
			}
			d := during{addListener(t, db, test.session), addFakeServer(t, db, fake), func() { close(unplugged) }, cancel}

			received := 0
			var endedAt time.Time
			// The last one can still be busy after the stream ended
			var sending sync.Mutex
			// Not while sending, then the client would be slow and lose audio
			var changes sync.WaitGroup
			defer changes.Wait()
			err := SvcStreamAudio(ctx, db, d.admin, withToken, &genmicrophone.StreamAudioRequest{MicrophoneServerUuid: d.server.UUID.String(), MicrophoneUuid: micUUID.String()},
				func(response *genmicrophone.StreamAudioResponse) error {
					sending.Lock()
					defer sending.Unlock()
					if want := microphonetest.MakeChunk(received); !proto.Equal(response.Chunk, want) {
						t.Errorf("chunk %d: got first sample %d", received, response.Chunk.GetFirstSample())
					}
					received++
					switch received {
					case 10:
						// Changes that don't matter, also to the user
						changes.Go(func() {
							set(ctx, microphone.Collection, d.server.UUID, "name", "Back "+name)
							set(ctx, user.Collection, d.admin.UUID, "alias", "The One")
						})
					case 60:
						endedAt = time.Now()
						changes.Go(func() { test.end(ctx, d) })
					}
					return nil
				})
			endedAfter := time.Now()
			sending.Lock()
			defer sending.Unlock()
			took := endedAfter.Sub(endedAt)
			if received < 60 || status.Code(err) != test.want || !strings.Contains(err.Error(), test.message) || strings.Contains(err.Error(), "secret") {
				t.Errorf("got %d chunks, then %v", received, err)
			}
			if test.session == time.Minute && took > time.Second {
				t.Errorf("took %s to end", took)
			}
			microphonetest.Eventually(t, 200*time.Millisecond, "the microphone server isn't used anymore", func() bool {
				return fake.Streams.Load() == 0 && fake.Connections.Load() == 0
			})
		})
	}
}

// TestStreamAudioRefused checks what happens if listening isn't possible at all
//
// # Parameters
//
//   - t:
func TestStreamAudioRefused(t *testing.T) {
	db := mongotest.NewDB(t)
	admin := addListener(t, db, time.Minute)
	fake := microphonetest.Start(t, func(*genbackend.StreamAudioRequest, grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
		return status.Error(codes.NotFound, "secret")
	}, nil)
	online := addFakeServer(t, db, fake)
	offline := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Offline", URL: "http://127.0.0.1:1", Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(t.Context(), db, offline); problem != nil {
		t.Fatal(problem)
	}

	listen := func(token, server, mic string) error {
		return SvcStreamAudio(t.Context(), db, admin, user.Credential{HashedSessionToken: token}, &genmicrophone.StreamAudioRequest{MicrophoneServerUuid: server, MicrophoneUuid: mic},
			func(*genmicrophone.StreamAudioResponse) error {
				t.Error("got audio")
				return nil
			})
	}
	mic := uuid.NewString()
	for name, test := range map[string]struct {
		err     error
		want    codes.Code
		message string
	}{
		"invalid server":     {listen("token", "x", mic), codes.InvalidArgument, "microphone server isn't valid"},
		"invalid microphone": {listen("token", online.UUID.String(), ""), codes.InvalidArgument, "microphone isn't valid"},
		"unknown server":     {listen("token", uuid.NewString(), mic), codes.NotFound, "server not found"},
		"offline":            {listen("token", offline.UUID.String(), mic), codes.Unavailable, "is offline"},
		"not plugged in":     {listen("token", online.UUID.String(), mic), codes.NotFound, "isn't plugged in"},
		"other session":      {listen("other", online.UUID.String(), mic), codes.Unauthenticated, "Not logged in"},
	} {
		if status.Code(test.err) != test.want || !strings.Contains(test.err.Error(), test.message) {
			t.Errorf("%s: got %v", name, test.err)
		}
	}
	checkNothingLeft(t, fake)
}

// TestSlowListener checks that a slow client loses the oldest audio instead of getting
// a delay, and that one that is stuck is stopped
//
// # Parameters
//
//   - t:
func TestSlowListener(t *testing.T) {
	db := mongotest.NewDB(t)
	slowClientTimeout = 2 * time.Second
	const period = 10 * time.Millisecond
	admin := addListener(t, db, time.Minute)
	var sent atomic.Int64
	fake := microphonetest.Start(t, func(_ *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
		for number := 0; stream.Context().Err() == nil; number++ {
			time.Sleep(period)
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: microphonetest.MakeChunk(number)}); err != nil {
				return err
			}
			sent.Store(int64(number))
		}
		return stream.Context().Err()
	}, nil)
	server := addFakeServer(t, db, fake)

	stuck, streamEnded := make(chan struct{}), make(chan struct{})
	received := 0
	var last atomic.Int64
	last.Store(-1)
	err := SvcStreamAudio(t.Context(), db, admin, withToken, &genmicrophone.StreamAudioRequest{MicrophoneServerUuid: server.UUID.String(), MicrophoneUuid: uuid.NewString()},
		func(response *genmicrophone.StreamAudioResponse) error {
			number := response.Chunk.GetFirstSample() / microphonetest.ChunkSamples
			if number <= last.Load() || !proto.Equal(response.Chunk, microphonetest.MakeChunk(int(number))) {
				t.Errorf("got chunk %d after %d", number, last.Load())
			}
			// A few extra, for the ones that are on their way
			if behind := sent.Load() - number; behind > maxWaitingChunks+3 {
				t.Errorf("chunk %d is %d behind", number, behind)
			}
			last.Store(number)
			received++
			if received == 20 {
				close(stuck)
				// The same as gRPC, this only stops when the stream does
				<-streamEnded
				return status.Error(codes.Canceled, "")
			}
			// Much slower than the audio
			time.Sleep(5 * period)
			return nil
		})
	select {
	case <-stuck:
	default:
		t.Error("wasn't stuck yet")
	}
	if status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "too slow") {
		t.Errorf("got %v", err)
	}
	if last.Load() < 50 {
		t.Errorf("nothing was dropped, the last chunk was %d", last.Load())
	}
	close(streamEnded)
	checkNothingLeft(t, fake)
}

// TestUpdateMicrophoneSettings checks that settings are passed on the way they were
// sent, and so are the problems
//
// # Parameters
//
//   - t:
func TestUpdateMicrophoneSettings(t *testing.T) {
	db := mongotest.NewDB(t)
	admin := &user.DBUser{Username: "admin"}
	mic := uuid.NewString()
	var got *genbackend.UpdateMicrophoneSettingsRequest
	var answer *genbackend.UpdateMicrophoneSettingsResponse
	fake := microphonetest.Start(t, nil, func(_ context.Context, req *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
		got = req
		return answer, nil
	})
	server := addFakeServer(t, db, fake)
	offline := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Offline", URL: "http://127.0.0.1:1", Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(t.Context(), db, offline); problem != nil {
		t.Fatal(problem)
	}
	id := server.UUID.String()

	changed := &genmicrophone.Microphone{Uuid: mic, Name: "Blue Yeti", Settings: &genmicrophone.MicrophoneSettings{GainDb: 3}}
	answer = &genbackend.UpdateMicrophoneSettingsResponse{Result: &genbackend.UpdateMicrophoneSettingsResponse_Microphone{Microphone: changed}}
	for name, test := range map[string]struct {
		send *genmicrophone.UpdateMicrophoneSettingsRequest
		want *genbackend.UpdateMicrophoneSettingsRequest
	}{
		"nothing": {&genmicrophone.UpdateMicrophoneSettingsRequest{}, &genbackend.UpdateMicrophoneSettingsRequest{}},
		"zeros": {&genmicrophone.UpdateMicrophoneSettingsRequest{GainDb: new(0.0), HighPassHz: new(int32(0)), LowPassHz: new(int32(0))},
			&genbackend.UpdateMicrophoneSettingsRequest{GainDb: new(0.0), HighPassHz: new(int32(0)), LowPassHz: new(int32(0))}},
		"some": {&genmicrophone.UpdateMicrophoneSettingsRequest{GainDb: new(-3.5), LowPassHz: new(int32(0))},
			&genbackend.UpdateMicrophoneSettingsRequest{GainDb: new(-3.5), LowPassHz: new(int32(0))}},
		"all": {&genmicrophone.UpdateMicrophoneSettingsRequest{GainDb: new(6.0), HighPassHz: new(int32(80)), LowPassHz: new(int32(7000))},
			&genbackend.UpdateMicrophoneSettingsRequest{GainDb: new(6.0), HighPassHz: new(int32(80)), LowPassHz: new(int32(7000))}},
	} {
		test.send.MicrophoneServerUuid, test.send.MicrophoneUuid, test.want.MicrophoneUuid = id, mic, mic
		response := SvcUpdateMicrophoneSettings(t.Context(), db, admin, test.send)
		if !proto.Equal(response.GetMicrophone(), changed) || !proto.Equal(got, test.want) {
			t.Errorf("%s: sent %v, got %v", name, got, response)
		}
	}

	problems := &genutil.ProblemList{Problems: []*genutil.Problem{
		{ProblemType: genutil.ProblemType_INVALID_INPUT, Message: "Too loud", Field: new(genutil.Field_GAIN_DB)},
		{ProblemType: genutil.ProblemType_SERVER_ERROR, Message: "Unable to save"},
	}}
	answer = &genbackend.UpdateMicrophoneSettingsResponse{Result: &genbackend.UpdateMicrophoneSettingsResponse_Problems{Problems: problems}}
	update := func(server, mic string) *genutil.ProblemList {
		return SvcUpdateMicrophoneSettings(t.Context(), db, admin, &genmicrophone.UpdateMicrophoneSettingsRequest{MicrophoneServerUuid: server, MicrophoneUuid: mic}).GetProblems()
	}
	if passedOn := update(id, mic); !proto.Equal(passedOn, problems) {
		t.Errorf("got %v", passedOn)
	}
	checkFields(t, "invalid UUIDs", update("x", "y"), genutil.Field_MICROPHONE_SERVER_UUID, genutil.Field_MICROPHONE_UUID)
	for want, server := range map[genutil.ProblemType]string{
		genutil.ProblemType_NOT_FOUND:   uuid.NewString(),
		genutil.ProblemType_UNAVAILABLE: offline.UUID.String(),
	} {
		problems := update(server, mic)
		checkFields(t, want.String(), problems, genutil.Field_MICROPHONE_SERVER_UUID)
		if problems.GetProblems()[0].GetProblemType() != want {
			t.Errorf("%s: got %v", want, problems)
		}
	}
}
