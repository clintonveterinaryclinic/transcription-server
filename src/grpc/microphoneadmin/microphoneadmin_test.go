package microphoneadmin

import (
	"context"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphonetest"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
)

// TestStreamAudio listens through a real connection, with the interceptors. That
// matters for slow clients, because gRPC keeps some audio by itself.
//
// # Parameters
//
//   - t:
func TestStreamAudio(t *testing.T) {
	db := mongotest.NewDB(t)
	// The handlers use this one. Never the one from the environment.
	cfg := config.GetServerConfig()
	defer func(name string) { cfg.MongoDB = name }(cfg.MongoDB)
	cfg.MongoDB = db.Name()

	admin := user.DBUser{UUID: uuid.New(), Username: "neo", State: genuser.State_ACTIVE, Privileges: new(genuser.Privileges_ADMIN), Sessions: []user.Session{
		{UUID: uuid.New(), HashedSessionToken: *util.QuickInsecureHash("secret"), Expiration: time.Now().Unix() + 120}}}
	if problems := repository.RegisterUser(t.Context(), db, admin); problems != nil {
		t.Fatal(problems)
	}
	// 40 times faster than real time, so 100 seconds of audio only take 2.5 seconds
	fake := microphonetest.Start(t, microphonetest.StreamChunks(time.Millisecond), nil)
	server := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: fake.URL, Microphones: []microphone.Microphone{}}
	if problem := repository.AddMicrophoneServer(t.Context(), db, server); problem != nil {
		t.Fatal(problem)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// One stream at a time, so it also shows that an ended one isn't counted anymore
	ours := grpc.NewServer(grpc.ChainStreamInterceptor(grpcimpl.StreamInterceptors(db, 1)...))
	genmicrophone.RegisterMicrophoneAdminServer(ours, &Server{Tools: &grpcimpl.Tools{MongoClient: db.Client()}})
	go ours.Serve(listener)
	defer ours.Stop()

	listen := func(ctx context.Context) grpc.ServerStreamingClient[genmicrophone.StreamAudioResponse] {
		t.Helper()
		// The smallest window that is allowed, which is also what the app has
		conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithStaticStreamWindowSize(65535))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		stream, err := genmicrophone.NewMicrophoneAdminClient(conn).StreamAudio(metadata.AppendToOutgoingContext(ctx, grpcimpl.SessionTokenKey, "secret"),
			&genmicrophone.StreamAudioRequest{MicrophoneServerUuid: server.UUID.String(), MicrophoneUuid: uuid.NewString()})
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	receive := func(stream grpc.ServerStreamingClient[genmicrophone.StreamAudioResponse]) int {
		t.Helper()
		response, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		number := int(response.Chunk.GetFirstSample() / microphonetest.ChunkSamples)
		if !proto.Equal(response.Chunk, microphonetest.MakeChunk(number)) {
			t.Fatalf("chunk %d was changed", number)
		}
		return number
	}
	notListening := func(name string) {
		t.Helper()
		microphonetest.Eventually(t, time.Second, name+": stopped", func() bool {
			stacks := make([]byte, 1<<20)
			all := string(stacks[:runtime.Stack(stacks, true)])
			return fake.Streams.Load() == 0 && fake.Connections.Load() == 0 && !strings.Contains(all, "service.sendWaitingAudio") &&
				!strings.Contains(all, "service.SvcStreamAudio")
		})
	}

	// Stops reading for a while. Only what gRPC keeps by itself is old, about 64 KB on
	// both sides, and the rest is dropped.
	ctx, cancel := context.WithCancel(t.Context())
	stream := listen(ctx)
	for want := range 50 {
		if got := receive(stream); got != want {
			t.Fatalf("got chunk %d, want %d", got, want)
		}
	}
	time.Sleep(2 * time.Second)
	last, old := 49, 0
	for number := receive(stream); number == last+1; number = receive(stream) {
		last = number
		old++
	}
	t.Logf("got %d old chunks, %.1f seconds", old, float64(old*microphonetest.ChunkSamples)/16000)
	if old > 120 {
		t.Errorf("got %d old chunks after not reading for a while", old)
	}
	cancel()
	notListening("canceled")

	// Logged out while it isn't reading, so a response is stuck
	stream = listen(t.Context())
	receive(stream)
	time.Sleep(time.Second)
	if _, err := db.Collection(user.Collection).UpdateOne(t.Context(), bson.M{"_id": admin.UUID}, bson.M{"$set": bson.M{"sessions": bson.A{}}}); err != nil {
		t.Fatal(err)
	}
	notListening("logged out")
	for err = nil; err == nil; {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("logged out: got %v", err)
	}
}
