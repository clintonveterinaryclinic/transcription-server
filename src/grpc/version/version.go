package version

import (
	"context"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Set when building, see the Dockerfile:
//
//	go build -ldflags "-X github.com/clintonveterinaryclinic/transcription-server/src/grpc/version.version=1.2.3"
//
// Has to be a var, because the linker can't change a const.
var version = "dev"

// Server implements the Version service
type Server struct {
	genutil.UnimplementedVersionServer
}

// GetVersion
//
// # Parameters
//
//   - ctx:
//   - req:
//
// # Returns
//
//   - *genutil.GetVersionResponse:
//   - error:
func (s *Server) GetVersion(ctx context.Context, req *genutil.GetVersionRequest) (*genutil.GetVersionResponse, error) {
	return &genutil.GetVersionResponse{Version: version}, nil
}
