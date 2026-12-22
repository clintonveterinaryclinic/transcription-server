package main

import (
	"net"
	"strconv"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"google.golang.org/grpc"
)

func main() {
	config := config.GetServerConfig()
	listener := makeListener(config)
	server := grpc.NewServer()

	log.Info("Starting gRPC server")
	if err := server.Serve(*listener); err != nil {
		log.Error("Problem starting gRPC server:")
		log.Abort("%v", err)
	}
}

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
