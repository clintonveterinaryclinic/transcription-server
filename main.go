package main

import (
	"context"
	"net"
	"strconv"

	"github.com/clintonveterinaryclinic/transcription-server/src/analyzer"
	"github.com/clintonveterinaryclinic/transcription-server/src/answerer"
	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/microphoneclient"
	"github.com/clintonveterinaryclinic/transcription-server/src/model"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/analysis"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/chat"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/microphone"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/room"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/transcription"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/tree"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/mongowrap"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"github.com/clintonveterinaryclinic/transcription-server/src/service"
	"google.golang.org/grpc"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/auth/v1"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	gennoauth "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/noauth/v1"
	genroom "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/room/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	gentree "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/tree/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	grpcimpl "github.com/clintonveterinaryclinic/transcription-server/src/grpc"
	grpcanalysis "github.com/clintonveterinaryclinic/transcription-server/src/grpc/analysis"
	grpcauth "github.com/clintonveterinaryclinic/transcription-server/src/grpc/auth"
	grpcchat "github.com/clintonveterinaryclinic/transcription-server/src/grpc/chat"
	grpcmicrophoneadmin "github.com/clintonveterinaryclinic/transcription-server/src/grpc/microphoneadmin"
	grpcnoauth "github.com/clintonveterinaryclinic/transcription-server/src/grpc/noauth"
	grpcroom "github.com/clintonveterinaryclinic/transcription-server/src/grpc/room"
	grpctranscription "github.com/clintonveterinaryclinic/transcription-server/src/grpc/transcription"
	grpctree "github.com/clintonveterinaryclinic/transcription-server/src/grpc/tree"
	grpcuser "github.com/clintonveterinaryclinic/transcription-server/src/grpc/user"
	grpcuseradmin "github.com/clintonveterinaryclinic/transcription-server/src/grpc/useradmin"
	grpcversion "github.com/clintonveterinaryclinic/transcription-server/src/grpc/version"
)

// main
func main() {
	config := config.GetServerConfig()

	mongoClient := mongowrap.GetClient(config, model.NewRegistry())
	defer mongoClient.Disconnect(context.Background())

	db := mongoClient.Database(config.MongoDB)
	user.ApplyIndexes(context.Background(), db)
	room.ApplyIndexes(context.Background(), db)
	microphone.ApplyIndexes(context.Background(), db)
	transcription.ApplyIndexes(context.Background(), db)
	chat.ApplyIndexes(context.Background(), db)
	tree.ApplyIndexes(context.Background(), db)
	analysis.ApplyIndexes(context.Background(), db)
	if problems := service.MakeFirstAdmin(context.Background(), db, config); problems != nil {
		log.Abort("Unable to make the first admin: %v", problems)
	}

	tools := grpcimpl.Tools{
		MongoClient: mongoClient,
		Recorder:    recorder.New(db, config.AIURL),
		Answerer:    answerer.New(db, config.AIURL),
	}

	listener := makeListener(config)
	server := grpc.NewServer(
		grpc.ChainUnaryInterceptor(grpcimpl.UnaryInterceptors(db)...),
		grpc.ChainStreamInterceptor(grpcimpl.StreamInterceptors(db, config.MaxOpenStreams)...),
	)
	registerServices(server, &tools)

	go microphoneclient.KeepConnected(context.Background(), db)
	go tools.Recorder.Run(context.Background())
	go tools.Answerer.Run(context.Background())
	go analyzer.Run(context.Background(), db, config.AIURL)

	log.Info("Starting gRPC server")
	if err := server.Serve(*listener); err != nil {
		log.Error("Problem starting gRPC server:")
		log.Abort("%v", err)
	}
}

// registerServices adds every service that clients can use.
//
// # Parameters
//
//   - server:
//   - tools:
func registerServices(server *grpc.Server, tools *grpcimpl.Tools) {
	gennoauth.RegisterNoAuthServer(server, &grpcnoauth.Server{Tools: tools})
	genuser.RegisterUserServiceServer(server, &grpcuser.Server{Tools: tools})
	genuser.RegisterUserAdminServer(server, &grpcuseradmin.Server{Tools: tools})
	genauth.RegisterAuthServer(server, &grpcauth.Server{Tools: tools})
	genmicrophone.RegisterMicrophoneAdminServer(server, &grpcmicrophoneadmin.Server{Tools: tools})
	genroom.RegisterRoomServiceServer(server, &grpcroom.Server{Tools: tools})
	gentranscription.RegisterTranscriptionServiceServer(server, &grpctranscription.Server{Tools: tools})
	genchat.RegisterChatServiceServer(server, &grpcchat.Server{Tools: tools})
	gentree.RegisterTreeServiceServer(server, &grpctree.Server{Tools: tools})
	genanalysis.RegisterAnalysisServiceServer(server, &grpcanalysis.Server{Tools: tools})
	genutil.RegisterVersionServer(server, &grpcversion.Server{})
}

// makeListener
//
// # Parameters
//
//   - config:
//
// # Returns
//
//   - *net.Listener:
func makeListener(config *config.ServerConfig) *net.Listener {
	if config.ServerIP == nil {
		listener, err := net.Listen("tcp", ":"+strconv.Itoa(config.ServerPort))
		if err != nil {
			log.Error("Unable to start server listener:")
			log.Abort("%v", err)
		}
		return &listener
	}

	listener, err := net.Listen("tcp", *config.ServerIP+":"+strconv.Itoa(config.ServerPort))
	if err != nil {
		log.Error("Unable to start server listener:")
		log.Abort("%v", err)
	}
	return &listener
}
