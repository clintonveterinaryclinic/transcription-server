package main

import (
	"strings"
	"testing"

	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
)

// TestBackendIsSeparate checks that clients can't use the services of our other
// servers through this one, and that what we send to clients doesn't need them
//
// # Parameters
//
//   - t:
func TestBackendIsSeparate(t *testing.T) {
	server := grpc.NewServer()
	registerServices(server, &grpcimpl.Tools{})
	services := server.GetServiceInfo()
	if len(services) == 0 {
		t.Error("no services are registered")
	}
	for name := range services {
		if strings.HasPrefix(name, grpcimpl.BackendPackages) {
			t.Errorf("%s runs on another server, so it can't be registered here", name)
		}
	}

	backendDir := strings.ReplaceAll(grpcimpl.BackendPackages, ".", "/")
	found := false
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(file.Path(), backendDir) {
			found = true
			return true
		}
		for i := range file.Imports().Len() {
			if imported := file.Imports().Get(i).Path(); strings.HasPrefix(imported, backendDir) {
				t.Errorf("%s can't import %s, because the app doesn't have it", file.Path(), imported)
			}
		}
		return true
	})
	if !found {
		t.Errorf("there are no protos in %s", backendDir)
	}
}
