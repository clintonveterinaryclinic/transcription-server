package user

import "github.com/google/uuid"

// Credential is what a request was made with. Exactly one of these is set.
type Credential struct {
	// Hash of the session token
	HashedSessionToken string

	// UUID of the API key
	APIKeyUUID uuid.UUID
}

// IsSession is if the request was made by someone who is logged in
func (c Credential) IsSession() bool {
	return c.HashedSessionToken != ""
}

// IsAPIKey is if the request was made with an API key
func (c Credential) IsAPIKey() bool {
	return c.APIKeyUUID != uuid.Nil
}

// CheckCredential checks if this user can still make requests with a credential. Doesn't
// check the user themselves, they can be disabled.
//
// # Parameters
//
//   - credential: Of a request that this user made. The secret of an API key isn't checked again, because it can't change.
//
// # Returns
//
//   - bool: False if it's expired or paused, or if the user doesn't have it anymore
//   - *int64: When it expires, seconds since epoch. Nil if it never does, or if it's not valid.
func (u *DBUser) CheckCredential(credential Credential) (bool, *int64) {
	if credential.IsSession() {
		if session := u.FindSession(credential.HashedSessionToken); session != nil && !session.IsExpired() {
			return true, &session.Expiration
		}
		return false, nil
	}
	if credential.IsAPIKey() {
		if key := u.FindAPIKey(credential.APIKeyUUID); key != nil && key.IsUsable() {
			return true, key.Expiration
		}
	}
	return false, nil
}
