package model

import (
	"fmt"
	"reflect"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	privilegesType = reflect.TypeOf(genuser.Privileges(0))
	uuidType       = reflect.TypeOf(uuid.UUID{})
)

// NewRegistry is the default registry plus codecs for how we store these types:
//   - genuser.Privileges as its name ("DOCTOR"), not a number
//   - uuid.UUID as binary subtype 4
//
// Set it on the client (options.Client().SetRegistry) so decoding results,
// filters and updates all use it, e.g. bson.M{"privileges": genuser.Privileges_DOCTOR}
// is sent as "DOCTOR".
func NewRegistry() *bson.Registry {
	reg := bson.NewRegistry()

	reg.RegisterTypeEncoder(privilegesType, bson.ValueEncoderFunc(encodePrivileges))
	reg.RegisterTypeDecoder(privilegesType, bson.ValueDecoderFunc(decodePrivileges))
	reg.RegisterTypeEncoder(uuidType, bson.ValueEncoderFunc(encodeUUID))
	reg.RegisterTypeDecoder(uuidType, bson.ValueDecoderFunc(decodeUUID))

	return reg
}

func encodePrivileges(_ bson.EncodeContext, vw bson.ValueWriter, v reflect.Value) error {
	name, ok := genuser.Privileges_name[int32(v.Int())]
	if !ok {
		return fmt.Errorf("unknown privileges %d", v.Int())
	}
	return vw.WriteString(name)
}

func decodePrivileges(_ bson.DecodeContext, vr bson.ValueReader, v reflect.Value) error {
	if vr.Type() != bson.TypeString {
		return fmt.Errorf("privileges must be a string, got BSON type %s", vr.Type())
	}
	name, err := vr.ReadString()
	if err != nil {
		return err
	}
	n, ok := genuser.Privileges_value[name]
	if !ok {
		return fmt.Errorf("unknown privileges %q", name)
	}
	v.SetInt(int64(n))
	return nil
}

func encodeUUID(_ bson.EncodeContext, vw bson.ValueWriter, v reflect.Value) error {
	u := v.Interface().(uuid.UUID)
	return vw.WriteBinaryWithSubtype(u[:], bson.TypeBinaryUUID)
}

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
