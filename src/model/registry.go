package model

import (
	"fmt"
	"reflect"

	genanalysis "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/analysis/v1"
	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genchat "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/chat/v1"
	gentranscription "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/transcription/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genwebhook "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/webhook/v1"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	privilegesType     = reflect.TypeOf(genuser.Privileges(0))
	stateType          = reflect.TypeOf(genuser.State(0))
	recordingStateType = reflect.TypeOf(gentranscription.RecordingState(0))
	actorType          = reflect.TypeOf(genchat.Actor(0))
	chatStateType      = reflect.TypeOf(genchat.ChatState(0))
	analysisStateType  = reflect.TypeOf(genanalysis.AnalysisState(0))
	webhookStateType   = reflect.TypeOf(genwebhook.WebhookState(0))
	webhookVerbType    = reflect.TypeOf(genwebhook.WebhookVerb(0))
	apiKeyStateType    = reflect.TypeOf(genapikey.ApiKeyState(0))
	uuidType           = reflect.TypeOf(uuid.UUID{})
)

// NewRegistry is the default registry plus codecs for how we store these types:
//   - Enums, like genuser.Privileges, as their name ("DOCTOR"), not a number
//   - uuid.UUID as binary subtype 4
//
// Set it on the client (options.Client().SetRegistry) so decoding results,
// filters and updates all use it, e.g. bson.M{"privileges": genuser.Privileges_DOCTOR}
// is sent as "DOCTOR".
//
// # Returns
//
//   - *bson.Registry:
func NewRegistry() *bson.Registry {
	reg := bson.NewRegistry()

	registerEnum(reg, privilegesType, genuser.Privileges_name, genuser.Privileges_value)
	registerEnum(reg, stateType, genuser.State_name, genuser.State_value)
	registerEnum(reg, recordingStateType, gentranscription.RecordingState_name, gentranscription.RecordingState_value)
	registerEnum(reg, actorType, genchat.Actor_name, genchat.Actor_value)
	registerEnum(reg, chatStateType, genchat.ChatState_name, genchat.ChatState_value)
	registerEnum(reg, analysisStateType, genanalysis.AnalysisState_name, genanalysis.AnalysisState_value)
	registerEnum(reg, webhookStateType, genwebhook.WebhookState_name, genwebhook.WebhookState_value)
	registerEnum(reg, webhookVerbType, genwebhook.WebhookVerb_name, genwebhook.WebhookVerb_value)
	registerEnum(reg, apiKeyStateType, genapikey.ApiKeyState_name, genapikey.ApiKeyState_value)
	reg.RegisterTypeEncoder(uuidType, bson.ValueEncoderFunc(encodeUUID))
	reg.RegisterTypeDecoder(uuidType, bson.ValueDecoderFunc(decodeUUID))

	return reg
}

// Stores a protobuf enum as its name. names and values are the maps generated
// with the enum, e.g. genuser.State_name and genuser.State_value.
//
// # Parameters
//
//   - reg:
//   - enum:
//   - names:
//   - values:
func registerEnum(reg *bson.Registry, enum reflect.Type, names map[int32]string, values map[string]int32) {
	reg.RegisterTypeEncoder(enum, bson.ValueEncoderFunc(func(_ bson.EncodeContext, vw bson.ValueWriter, v reflect.Value) error {
		name, ok := names[int32(v.Int())]
		if !ok {
			return fmt.Errorf("unknown %s %d", enum, v.Int())
		}
		return vw.WriteString(name)
	}))
	reg.RegisterTypeDecoder(enum, bson.ValueDecoderFunc(func(_ bson.DecodeContext, vr bson.ValueReader, v reflect.Value) error {
		if vr.Type() != bson.TypeString {
			return fmt.Errorf("%s must be a string, got BSON type %s", enum, vr.Type())
		}
		name, err := vr.ReadString()
		if err != nil {
			return err
		}
		n, ok := values[name]
		if !ok {
			return fmt.Errorf("unknown %s %q", enum, name)
		}
		v.SetInt(int64(n))
		return nil
	}))
}

// encodeUUID
//
// # Parameters
//
//   - vw:
//   - v:
//
// # Returns
//
//   - error:
func encodeUUID(_ bson.EncodeContext, vw bson.ValueWriter, v reflect.Value) error {
	u := v.Interface().(uuid.UUID)
	return vw.WriteBinaryWithSubtype(u[:], bson.TypeBinaryUUID)
}

// decodeUUID
//
// # Parameters
//
//   - vr:
//   - v:
//
// # Returns
//
//   - error:
func decodeUUID(_ bson.DecodeContext, vr bson.ValueReader, v reflect.Value) error {
	if vr.Type() != bson.TypeBinary {
		return fmt.Errorf("uuid must be binary, got BSON type %s", vr.Type())
	}
	data, subtype, err := vr.ReadBinary()
	if err != nil {
		return err
	}
	if subtype != bson.TypeBinaryUUID {
		return fmt.Errorf("uuid must be binary subtype %d, got %d", bson.TypeBinaryUUID, subtype)
	}
	u, err := uuid.FromBytes(data)
	if err != nil {
		return err
	}
	v.Set(reflect.ValueOf(u))
	return nil
}
