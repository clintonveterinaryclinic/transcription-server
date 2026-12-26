package service

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"

	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"

	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Between the UUID and the secret of an API key. Never in either of them.
const apiKeySeparator = "."

// bcrypt ignores everything after this, so a longer secret could be wrong and still match
const maxAPIKeySecretLen = 72

// joinAPIKey makes what a device sends. The UUID is in it because a bcrypt hash can't be
// searched for, every hash of the same secret is different.
func joinAPIKey(apiKeyUUID uuid.UUID, secret string) string {
	return apiKeyUUID.String() + apiKeySeparator + secret
}

// GetUserFromAPIKey gets the user that an API key belongs to, if it can be used right now.
// Why it can't is only in the logs, never tell the client.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - key: The whole API key sent by the client. Never logged, also if it isn't valid.
//
// # Returns
//
//   - *user.DBUser: The owner, who is active. Nil if the API key can't be used.
//   - user.Credential: The API key, for AuthInfo and streams
//   - *genutil.Problem: Set if we couldn't check it, which doesn't mean that it's invalid. Nil if there were no problems.
func GetUserFromAPIKey(ctx context.Context, db *mongo.Database, key string) (*user.DBUser, user.Credential, *genutil.Problem) {
	id, secret, _ := strings.Cut(key, apiKeySeparator)
	apiKeyUUID, err := uuid.Parse(id)
	if err != nil || secret == "" || len(secret) > maxAPIKeySecretLen {
		log.Warn("An API key doesn't look like one")
		return nil, user.Credential{}, nil
	}

	owner, problem := repository.FindUserByAPIKey(ctx, db, apiKeyUUID)
	if problem != nil {
		return nil, user.Credential{}, problem
	}
	if owner == nil {
		log.Warn("API key %s doesn't exist", apiKeyUUID)
		return nil, user.Credential{}, nil
	}

	// All of this before the secret, because checking that is slow
	found := owner.FindAPIKey(apiKeyUUID)
	switch {
	case owner.State != genuser.State_ACTIVE:
		log.Warn("API key %s can't be used, because user %s is %s", apiKeyUUID, owner.Username, owner.State)
		return nil, user.Credential{}, nil
	case !found.IsUsable():
		log.Warn("API key %s of user %s is paused or expired", apiKeyUUID, owner.Username)
		return nil, user.Credential{}, nil
	case !checkedSecrets.isRight(apiKeyUUID, secret, found.HashedSecret):
		log.Warn("Wrong secret for API key %s of user %s", apiKeyUUID, owner.Username)
		return nil, user.Credential{}, nil
	}
	return owner, user.Credential{APIKeyUUID: apiKeyUUID}, nil
}

// Most API keys to remember. More still work, but are sometimes slower. Each one is about
// 200 bytes.
const maxCheckedSecrets = 10_000

var checkedSecrets = secretCache{checked: map[uuid.UUID]checkedSecret{}, limit: maxCheckedSecrets}

// secretCache remembers which secrets of API keys were right. Checking one with bcrypt
// takes about 50 ms, and a device sends it with every request. Only in memory, never save
// or log it.
//
// It only replaces bcrypt. If the API key can be used is still read from the database
// every time.
type secretCache struct {
	lock    sync.RWMutex
	checked map[uuid.UUID]checkedSecret
	limit   int
}

// A secret that was right
type checkedSecret struct {
	// The bcrypt hash it was checked with
	hashed string

	// SHA-256, so the secret itself isn't in memory longer than it has to be. Can't be
	// guessed, because the secrets are long and random.
	quickHash [sha256.Size]byte
}

// isRight checks the secret of an API key. Only uses bcrypt if this one wasn't checked
// before.
//
// # Parameters
//
//   - apiKeyUUID:
//   - secret: From the client
//   - hashed: bcrypt hash from the database, as it is now
//
// # Returns
//
//   - bool:
func (c *secretCache) isRight(apiKeyUUID uuid.UUID, secret, hashed string) bool {
	entry := checkedSecret{hashed: hashed, quickHash: sha256.Sum256([]byte(secret))}
	c.lock.RLock()
	known, found := c.checked[apiKeyUUID]
	c.lock.RUnlock()
	// Comparing SHA-256 hashes doesn't have to take the same time every time. How much of
	// it is the same says nothing about the secret.
	if found && known == entry {
		return true
	}

	// Not while locked, others would have to wait for it
	if !util.PasswordAndHashAreEqual(secret, hashed) {
		return false
	}
	c.lock.Lock()
	defer c.lock.Unlock()
	if _, found := c.checked[apiKeyUUID]; !found && len(c.checked) >= c.limit {
		// Deleted ones are never removed, so make room. Any of them will do.
		for old := range c.checked {
			delete(c.checked, old)
			break
		}
	}
	c.checked[apiKeyUUID] = entry
	return true
}
