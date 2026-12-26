package grpc

import (
	"github.com/clintonveterinaryclinic/transcription-server/src/answerer"
	"github.com/clintonveterinaryclinic/transcription-server/src/recorder"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type Tools struct {
	MongoClient *mongo.Client
	Recorder    *recorder.Recorder
	Answerer    *answerer.Answerer
}
