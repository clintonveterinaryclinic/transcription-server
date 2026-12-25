package microphoneclient

import (
	"context"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongotest"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
)

// fakeServer is a microphone server that sends what it gets from the channel
type fakeServer struct {
	genbackend.UnimplementedMicrophoneBackendServer
	send chan []*genmicrophone.Microphone
	open atomic.Int32
}

func (f *fakeServer) WatchAvailableMicrophones(_ *genbackend.WatchAvailableMicrophonesRequest, stream grpc.ServerStreamingServer[genbackend.WatchAvailableMicrophonesResponse]) error {
	f.open.Add(1)
	defer f.open.Add(-1)
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case microphones := <-f.send:
			if err := stream.Send(&genbackend.WatchAvailableMicrophonesResponse{Microphones: microphones}); err != nil {
				return err
			}
		}
	}
}

// start runs a fake microphone server. An empty address uses any free port.
func start(t *testing.T, address string, options ...grpc.ServerOption) (*fakeServer, *grpc.Server, string) {
	t.Helper()
	if address == "" {
		address = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	fake, server := &fakeServer{send: make(chan []*genmicrophone.Microphone, 1)}, grpc.NewServer(options...)
	genbackend.RegisterMicrophoneBackendServer(server, fake)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	return fake, server, listener.Addr().String()
}

// eventually fails the test if the condition doesn't become true
func eventually(t *testing.T, name string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !condition(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: didn't happen", name)
		}
	}
}

// waitFor waits until the microphone server in the database has these microphones,
// by name
func waitFor(t *testing.T, name string, db *mongo.Database, id uuid.UUID, online bool, want ...string) {
	t.Helper()
	eventually(t, name, func() bool {
		server, problem := repository.FindMicrophoneServerByUUID(t.Context(), db, id)
		if problem != nil || server == nil {
			t.Fatalf("%s: got %v, %v", name, server, problem)
		}
		var got []string
		for _, mic := range server.Microphones {
			got = append(got, mic.Name)
		}
		return server.Online == online && slices.Equal(got, want)
	})
}

// TestKeepConnected checks that microphones are saved, and that we follow what
// happens to the microphone servers, both in the database and to their connection
//
// # Parameters
//
//   - t:
func TestKeepConnected(t *testing.T) {
	db := mongotest.NewDB(t)
	retryPeriod = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		KeepConnected(ctx, db)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	mic := func(name string) *genmicrophone.Microphone {
		return &genmicrophone.Microphone{Uuid: uuid.NewString(), Port: "usb-1", Name: name, Settings: &genmicrophone.MicrophoneSettings{GainDb: 3, LowPassHz: 8000}}
	}

	// Added while running
	first, server, address := start(t, "")
	added := microphone.DBMicrophoneServer{UUID: uuid.New(), Name: "Front", URL: "http://" + address}
	if problem := repository.AddMicrophoneServer(ctx, db, added); problem != nil {
		t.Fatal(problem)
	}
	first.send <- []*genmicrophone.Microphone{mic("A"), {Uuid: "x", Name: "Invalid"}, mic("B")}
	waitFor(t, "added", db, added.UUID, true, "A", "B")
	if saved, _ := repository.FindMicrophoneServerByUUID(ctx, db, added.UUID); saved.Microphones[0].Port != "usb-1" || *saved.Microphones[0].Settings != (microphone.Settings{GainDB: 3, LowPassHz: 8000}) {
		t.Errorf("got %+v", saved.Microphones[0])
	}
	first.send <- []*genmicrophone.Microphone{mic("B")}
	waitFor(t, "unplugged", db, added.UUID, true, "B")
	first.send <- nil
	waitFor(t, "none left", db, added.UUID, true)
	first.send <- []*genmicrophone.Microphone{mic("C")}
	waitFor(t, "plugged in", db, added.UUID, true, "C")

	// Keeps its microphones while it's offline
	server.Stop()
	waitFor(t, "offline", db, added.UUID, false, "C")
	first, _, _ = start(t, address)
	first.send <- []*genmicrophone.Microphone{mic("D")}
	waitFor(t, "online again", db, added.UUID, true, "D")
	if got := first.open.Load(); got != 1 {
		t.Errorf("%d streams are open", got)
	}

	// Another URL. A new name doesn't disconnect it.
	second, _, secondAddress := start(t, "")
	if _, problem := repository.EditMicrophoneServer(ctx, db, added.UUID, microphone.Update{URL: new("http://" + secondAddress)}); problem != nil {
		t.Fatal(problem)
	}
	second.send <- []*genmicrophone.Microphone{mic("E")}
	waitFor(t, "other URL", db, added.UUID, true, "E")
	eventually(t, "the old URL is disconnected", func() bool { return first.open.Load() == 0 })
	if _, problem := repository.EditMicrophoneServer(ctx, db, added.UUID, microphone.Update{Name: new("Back")}); problem != nil {
		t.Fatal(problem)
	}
	second.send <- []*genmicrophone.Microphone{mic("F")}
	waitFor(t, "other name", db, added.UUID, true, "F")

	if _, problem := repository.DeleteMicrophoneServer(ctx, db, added.UUID); problem != nil {
		t.Fatal(problem)
	}
	eventually(t, "a deleted server is disconnected", func() bool { return second.open.Load() == 0 })
}

// TestTLS checks that https URLs use TLS, and that the certificate has to be trusted
//
// # Parameters
//
//   - t:
func TestTLS(t *testing.T) {
	// It has a certificate for 127.0.0.1, but not for localhost
	https := httptest.NewTLSServer(nil)
	defer https.Close()
	roots := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: https.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	// Only read once, so nothing else in this package can use TLS before this
	t.Setenv("SSL_CERT_FILE", roots)

	secure, _, secureAddress := start(t, "", grpc.Creds(credentials.NewServerTLSFromCert(&https.TLS.Certificates[0])))
	plain, _, plainAddress := start(t, "")
	// Each of them only gets one stream, the other URLs never get that far
	secure.send <- nil
	plain.send <- nil
	_, port, err := net.SplitHostPort(secureAddress)
	if err != nil {
		t.Fatal(err)
	}
	for url, works := range map[string]bool{
		"https://" + secureAddress:  true,
		"http://" + plainAddress:    true,
		"https://" + plainAddress:   false,
		"http://" + secureAddress:   false,
		"https://localhost:" + port: false,
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		conn, err := Dial(url)
		if err != nil {
			t.Fatal(err)
		}
		stream, err := genbackend.NewMicrophoneBackendClient(conn).WatchAvailableMicrophones(ctx, &genbackend.WatchAvailableMicrophonesRequest{})
		if err == nil {
			_, err = stream.Recv()
		}
		if (err == nil) != works {
			t.Errorf("%s: got %v", url, err)
		}
		if !works && ctx.Err() != nil {
			t.Errorf("%s: timed out instead of failing", url)
		}
		conn.Close()
		cancel()
	}
}
