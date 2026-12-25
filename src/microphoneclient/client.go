// Package microphoneclient connects to the microphone servers. They never connect to
// us, and clients never connect to them.
package microphoneclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
)

// How long to wait before trying again, after a connection is lost or refused.
// Shorter in the tests.
var retryPeriod = 5 * time.Second

// The operating system uses this to notice that the other computer is gone, for
// example because it lost its power. A stream that never sends anything looks the
// same otherwise. Not the keepalive of gRPC, because the microphone servers end the
// connection if we do that more than once every 5 minutes.
var keepAlive = net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 5 * time.Second, Count: 3}

// Dial makes a connection to a microphone server. It connects when it's first used.
//
// # Parameters
//
//   - url: From microphone.NormalizeURL. https uses TLS.
//
// # Returns
//
//   - *grpc.ClientConn: The caller closes it
//   - error: If the URL isn't valid. Never because it's offline.
func Dial(url string) (*grpc.ClientConn, error) {
	address, useTLS, err := microphone.SplitURL(url)
	if err != nil {
		return nil, err
	}
	transport := insecure.NewCredentials()
	if useTLS {
		transport = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	dialer := net.Dialer{KeepAliveConfig: keepAlive}
	// passthrough, because the dialer already looks up the hostname
	return grpc.NewClient("passthrough:///"+address,
		grpc.WithTransportCredentials(transport),
		grpc.WithContextDialer(func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		}))
}

// connection is a microphone server that we are connected to, or trying to
type connection struct {
	url  string
	stop context.CancelFunc
}

// KeepConnected stays connected to every microphone server in the database, and saves
// which microphones they have. Notices by itself when one is added, changed, or
// deleted. Blocks until the context is canceled.
//
// # Parameters
//
//   - ctx: Cancel it to disconnect from all of them
//   - db: DB Client
func KeepConnected(ctx context.Context, db *mongo.Database) {
	var running sync.WaitGroup
	defer running.Wait()
	connections := map[uuid.UUID]connection{}

	for ctx.Err() == nil {
		for servers, problem := range repository.WatchMicrophoneServers(ctx, db) {
			// Already logged. The connections stay open while we try again.
			if problem != nil {
				break
			}

			urls := map[uuid.UUID]string{}
			for _, server := range servers {
				urls[server.UUID] = server.URL
			}
			// Deleted, or its URL changed
			for id, current := range connections {
				if urls[id] != current.url {
					current.stop()
					delete(connections, id)
				}
			}
			for id, url := range urls {
				if _, exists := connections[id]; exists {
					continue
				}
				connectionCtx, stop := context.WithCancel(ctx)
				connections[id] = connection{url: url, stop: stop}
				running.Go(func() { stayConnected(connectionCtx, db, id, url) })
			}
		}
		wait(ctx)
	}
}

// stayConnected connects to a microphone server, and again every time that fails.
// Blocks until the context is canceled.
func stayConnected(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID, url string) {
	// Only log it when something changes, it can be offline for days
	logged := codes.OK
	for {
		err := saveMicrophonesUntilDisconnected(ctx, db, serverUUID, url, func() {
			log.Info("Connected to the microphone server at %s", url)
			logged = codes.OK
		})
		if ctx.Err() != nil {
			return
		}
		if code := status.Code(err); code != logged {
			log.Warn("Not connected to the microphone server at %s, trying again every %s: %v", url, retryPeriod, err)
			logged = code
		}
		// Problems are already logged, and we try again next time
		repository.SetMicrophoneServerOffline(ctx, db, serverUUID, url)
		if !wait(ctx) {
			return
		}
	}
}

// saveMicrophonesUntilDisconnected connects to a microphone server once, and saves its
// microphones every time it sends them.
//
// # Parameters
//
//   - ctx: Cancel it to disconnect
//   - db: DB Client
//   - serverUUID:
//   - url:
//   - connected: Called once, after the first microphones are saved
//
// # Returns
//
//   - error: Why it ended. Never nil.
func saveMicrophonesUntilDisconnected(ctx context.Context, db *mongo.Database, serverUUID uuid.UUID, url string, connected func()) error {
	conn, err := Dial(url)
	if err != nil {
		return err
	}
	defer conn.Close()

	stream, err := genbackend.NewMicrophoneBackendClient(conn).WatchAvailableMicrophones(ctx, &genbackend.WatchAvailableMicrophonesRequest{})
	if err != nil {
		return err
	}
	for first := true; ; first = false {
		response, err := stream.Recv()
		if err != nil {
			return err
		}

		// Not nil, that would be saved as null
		microphones := []microphone.Microphone{}
		for _, sent := range response.GetMicrophones() {
			converted, err := microphone.FromProto(sent)
			if err != nil {
				log.Warn("Ignored a microphone of %s, because its UUID is %q", url, sent.GetUuid())
				continue
			}
			microphones = append(microphones, converted)
		}
		if repository.SaveMicrophones(ctx, db, serverUUID, url, microphones) != nil {
			// It only sends them again after a change, so connect again to get them
			return errors.New("unable to save its microphones")
		}
		if first {
			connected()
		}
	}
}

// wait waits for the retryPeriod. Returns false if the context is canceled.
func wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(retryPeriod):
		return true
	}
}
