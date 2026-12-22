package model

import (
	"bytes"
	"testing"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type testDoc struct {
	ID         uuid.UUID          `bson:"_id"`
	Privileges genuser.Privileges `bson:"privileges"`
	State      genuser.State      `bson:"state"`
}

// marshal
//
// # Parameters
//
//   - t:
//   - v:
//
// # Returns
//
//   - bson.Raw:
//   - error:
func marshal(t *testing.T, v any) (bson.Raw, error) {
	t.Helper()
	var buf bytes.Buffer
	enc := bson.NewEncoder(bson.NewDocumentWriter(&buf))
	enc.SetRegistry(NewRegistry())
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// unmarshal
//
// # Parameters
//
//   - raw:
//   - v:
//
// # Returns
//
//   - error:
func unmarshal(raw bson.Raw, v any) error {
	dec := bson.NewDecoder(bson.NewDocumentReader(bytes.NewReader(raw)))
	dec.SetRegistry(NewRegistry())
	return dec.Decode(v)
}

// TestRegistryRoundTrip
//
// # Parameters
//
//   - t:
func TestRegistryRoundTrip(t *testing.T) {
	in := testDoc{ID: uuid.New(), Privileges: genuser.Privileges_DOCTOR, State: genuser.State_ACTIVE}
	raw, err := marshal(t, in)
	if err != nil {
		t.Fatal(err)
	}

	if subtype, data := raw.Lookup("_id").Binary(); subtype != bson.TypeBinaryUUID || !bytes.Equal(data, in.ID[:]) {
		t.Errorf("_id stored as subtype %d, %x", subtype, data)
	}
	if name := raw.Lookup("privileges").StringValue(); name != "DOCTOR" {
		t.Errorf("privileges stored as %q", name)
	}
	if name := raw.Lookup("state").StringValue(); name != "ACTIVE" {
		t.Errorf("state stored as %q", name)
	}

	var out testDoc
	if err := unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("got %+v, want %+v", out, in)
	}
}

// TestRegistryRejectsBadValues
//
// # Parameters
//
//   - t:
func TestRegistryRejectsBadValues(t *testing.T) {
	if _, err := marshal(t, testDoc{Privileges: 99}); err == nil {
		t.Error("encoded unknown privileges")
	}

	for name, doc := range map[string]bson.D{
		"unknown privileges":   {{Key: "privileges", Value: "WIZARD"}},
		"numeric privileges":   {{Key: "privileges", Value: 2}},
		"unknown state":        {{Key: "state", Value: "ASLEEP"}},
		"string uuid":          {{Key: "_id", Value: uuid.NewString()}},
		"wrong uuid subtype":   {{Key: "_id", Value: bson.Binary{Data: make([]byte, 16)}}},
		"uuid of wrong length": {{Key: "_id", Value: bson.Binary{Subtype: bson.TypeBinaryUUID, Data: make([]byte, 3)}}},
	} {
		raw, err := bson.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := unmarshal(raw, &testDoc{}); err == nil {
			t.Errorf("%s: decoded without an error", name)
		}
	}
}
