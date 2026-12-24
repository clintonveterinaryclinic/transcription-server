package grpc

import (
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestStreamLimitInterceptor checks that streams are refused when too many are
// open, and allowed again after one ends
//
// # Parameters
//
//   - t:
func TestStreamLimitInterceptor(t *testing.T) {
	const maxOpen = 3
	limit := StreamLimitInterceptor(maxOpen)
	started, release := make(chan struct{}), make(chan struct{})
	open := func() error {
		return limit(nil, nil, &grpc.StreamServerInfo{FullMethod: "/test"}, func(any, grpc.ServerStream) error {
			started <- struct{}{}
			<-release
			return nil
		})
	}

	var wg sync.WaitGroup
	openAllowed := func() {
		wg.Go(func() {
			if err := open(); err != nil {
				t.Errorf("unexpected error: %v", err)
				started <- struct{}{}
			}
		})
		<-started
	}
	for range maxOpen {
		openAllowed()
	}
	// Refused ones may not use up a place
	for range 5 {
		if err := open(); status.Code(err) != codes.ResourceExhausted {
			t.Errorf("got %v, want ResourceExhausted", err)
		}
	}

	close(release)
	wg.Wait()
	openAllowed()
	wg.Wait()
}
