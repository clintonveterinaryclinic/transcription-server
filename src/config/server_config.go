package config

import (
	"encoding/json"
	"sync"

	"github.com/caarlos0/env/v11"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
)

type ServerConfig struct {
	ServerIP   *string `env:"SERVER_GRPC_IP"`
	ServerPort int     `env:"SERVER_GRPC_PORT,required"`
}

var server_config ServerConfig
var server_configOnce sync.Once

func GetServerConfig() *ServerConfig {
	server_configOnce.Do(func() {
		log.Debug("Loading config from environment variables...")

		err := env.Parse(&server_config)
		if err != nil {
			log.Error("Unable to load server config from environment:")
			log.Abort("%v", err)
		}

		log.Debug("Done:")
		val, err := json.MarshalIndent(server_config, "", "\t")
		if err != nil {
			log.Abort("Problem encoding server config as a string")
		}

		log.Info("Config: %s", val)
	})

	return &server_config
}
