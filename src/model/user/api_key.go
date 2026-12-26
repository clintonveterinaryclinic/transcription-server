package user

import (
	"strings"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
)

// Last second of the year 9999. Later ones don't fit in a time.Time, or in the dates of
// some clients.
const maxExpiration = 253402300799

// APIKey lets a device or program make requests as its owner, without logging in.
type APIKey struct {
	// Generated when it's made, and the first part of the key. Isn't secret. Immutable
	UUID uuid.UUID `bson:"api_key_uuid"`

	// Human readable. Not unique.
	Name string `bson:"name"`

	// Empty if there isn't any
	Description string `bson:"description,omitempty"`

	// Stored as its name: ACTIVE or PAUSED
	State genapikey.ApiKeyState `bson:"state"`

	// bcrypt hash of the second part of the key. Never send or log it. Immutable
	HashedSecret string `bson:"hashed_secret"`

	// Unix timestamp in seconds. Immutable
	Created int64 `bson:"created"`

	// Unix timestamp in seconds. Nil if it never expires. Immutable
	Expiration *int64 `bson:"expiration,omitempty"`
}

// IsExpired is if the API key can't be used anymore because of its expiration
func (k *APIKey) IsExpired() bool {
	return k.Expiration != nil && *k.Expiration <= time.Now().Unix()
}

// IsUsable is if requests can be made with the API key right now. Doesn't check the owner.
func (k *APIKey) IsUsable() bool {
	return k.State == genapikey.ApiKeyState_ACTIVE && !k.IsExpired()
}

// ToProto converts the API key to what we send to clients. Leaves out the hash.
//
// # Parameters
//
//   - owner: The user it belongs to
//
// # Returns
//
//   - *genapikey.ApiKey:
func (k *APIKey) ToProto(owner *DBUser) *genapikey.ApiKey {
	converted := &genapikey.ApiKey{
		Uuid:          k.UUID.String(),
		Name:          k.Name,
		State:         k.State,
		Created:       k.Created,
		Expiration:    k.Expiration,
		OwnerUuid:     owner.UUID.String(),
		OwnerUsername: owner.Username,
	}
	if k.Description != "" {
		converted.Description = new(k.Description)
	}
	return converted
}

// FindAPIKey finds the API key with this UUID.
//
// # Parameters
//
//   - apiKeyUUID:
//
// # Returns
//
//   - *APIKey: Nil if the user doesn't have it. May be paused or expired, see APIKey.IsUsable.
func (u *DBUser) FindAPIKey(apiKeyUUID uuid.UUID) *APIKey {
	for i := range u.APIKeys {
		if u.APIKeys[i].UUID == apiKeyUUID {
			return &u.APIKeys[i]
		}
	}
	return nil
}

// BuildAPIKey makes an active API key from the fields of a request, without the hash.
//
// # Parameters
//
//   - cfg:
//   - req: Request from the client. The name and description are trimmed here.
//
// # Returns
//
//   - *APIKey: Nil if there were problems
//   - *genutil.ProblemList: Everything that is wrong with the fields. Nil if there were no problems.
func BuildAPIKey(cfg *config.ServerConfig, req *genapikey.CreateApiKeyRequest) (*APIKey, *genutil.ProblemList) {
	now := time.Now().Unix()
	key := APIKey{
		UUID:        uuid.New(),
		Name:        strings.TrimSpace(req.GetName()),
		Description: strings.TrimSpace(req.GetDescription()),
		State:       genapikey.ApiKeyState_ACTIVE,
		Created:     now,
	}

	var problems []*genutil.Problem
	if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_NAME, key.Name, cfg.APIKeyNameMaxLen, cfg.APIKeyNameMinLen, true); problem != nil {
		problems = append(problems, problem)
	}
	if problem := util.GetNormalFieldStrRangeProblem(genutil.Field_DESCRIPTION, key.Description, cfg.APIKeyDescriptionMaxLen, 1, false); problem != nil {
		problems = append(problems, problem)
	}

	message := ""
	switch expires := req.GetExpires().(type) {
	case *genapikey.CreateApiKeyRequest_Expiration:
		if expires.Expiration <= now {
			message = "Must be in the future"
		} else if expires.Expiration > maxExpiration {
			message = "Is too far away"
		}
		key.Expiration = &expires.Expiration
	case *genapikey.CreateApiKeyRequest_Never:
		if !expires.Never {
			message = "Required"
		}
	default:
		message = "Required"
	}
	if message != "" {
		problems = append(problems, &genutil.Problem{ProblemType: genutil.ProblemType_INVALID_INPUT, Message: message, Field: new(genutil.Field_EXPIRATION)})
	}

	if len(problems) > 0 {
		return nil, &genutil.ProblemList{Problems: problems}
	}
	return &key, nil
}
