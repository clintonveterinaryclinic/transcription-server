package service

import (
	"context"
	"time"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"github.com/clintonveterinaryclinic/transcription-server/src/model/user"
	"github.com/clintonveterinaryclinic/transcription-server/src/repository"
	"github.com/clintonveterinaryclinic/transcription-server/src/util"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genapikey "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/apikey/v1"
	genuser "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/user/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// APIKeyScope is whose API keys a request can touch. ApiKeyService and ApiKeyAdmin do the
// same, except for this.
type APIKeyScope int

const (
	// OwnAPIKeys are the ones of the user who made the request. The ones of others don't exist.
	OwnAPIKeys APIKeyScope = iota

	// EveryonesAPIKeys are the ones of all users. Only for admins, the interceptor checks that.
	EveryonesAPIKeys
)

// owner is the user that the API keys have to belong to. Nil for everyone.
func (s APIKeyScope) owner(dbUser *user.DBUser) *uuid.UUID {
	if s == EveryonesAPIKeys {
		return nil
	}
	return &dbUser.UUID
}

// SvcCreateAPIKey makes an API key for the user who made the request.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - req: Request from the client
//
// # Returns
//
//   - *genapikey.CreateApiKeyResponse: Has the key itself, which can't be found out later. Never nil. Problems are safe to send to the client.
func SvcCreateAPIKey(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, req *genapikey.CreateApiKeyRequest) *genapikey.CreateApiKeyResponse {
	failed := func(problems *genutil.ProblemList) *genapikey.CreateApiKeyResponse {
		return &genapikey.CreateApiKeyResponse{Result: &genapikey.CreateApiKeyResponse_Problems{Problems: problems}}
	}
	cfg := config.GetServerConfig()
	key, problems := user.BuildAPIKey(cfg, req)
	if problems != nil {
		return failed(problems)
	}

	secret := util.MakeRandomAlphanumeric(cfg.APIKeyLen)
	hashed, err := util.HashPassword(secret)
	if err != nil {
		// Already logged by HashPassword
		return failed(util.MakeServerErrorList())
	}
	key.HashedSecret = hashed
	if problem := repository.AddAPIKey(ctx, db, dbUser.UUID, *key); problem != nil {
		return failed(util.ProblemToProblemList(problem))
	}
	log.Info("User %s made API key %s", dbUser.Username, key.UUID)
	return &genapikey.CreateApiKeyResponse{Result: &genapikey.CreateApiKeyResponse_Created{Created: &genapikey.CreatedApiKey{
		Details: key.ToProto(dbUser),
		Key:     joinAPIKey(key.UUID, secret),
	}}}
}

// SvcGetThisAPIKeyDetails gets the details of the API key that made the request.
//
// # Parameters
//
//   - dbUser: The user who made the request
//   - apiKeyUUID: UUID of the API key the request was made with
//
// # Returns
//
//   - *genapikey.GetThisApiKeyDetailsResponse: Nil if the user doesn't have this API key
func SvcGetThisAPIKeyDetails(dbUser *user.DBUser, apiKeyUUID uuid.UUID) *genapikey.GetThisApiKeyDetailsResponse {
	key := dbUser.FindAPIKey(apiKeyUUID)
	if key == nil {
		return nil
	}
	response := &genapikey.GetThisApiKeyDetailsResponse{ApiKey: key.ToProto(dbUser)}
	if key.Expiration != nil {
		// It could have expired since it was checked
		response.SecondsLeft = new(max(0, *key.Expiration-time.Now().Unix()))
	}
	return response
}

// SvcWatchAPIKeys sends API keys, and sends all of them again every time one changes. For
// the ones of everyone, it ends the stream if the user is no longer an ADMIN, because the
// interceptor only checks that when it starts. Blocks until the stream ends.
//
// # Parameters
//
//   - ctx: Context of the stream
//   - db: DB Client
//   - dbUser: The user who made the request
//   - credential: What the request was made with
//   - scope: Which ones to send
//   - send: Sends a response to the client
//
// # Returns
//
//   - error: Why the stream ended, safe to send to the client. Never nil.
func SvcWatchAPIKeys(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, credential user.Credential, scope APIKeyScope, send func(*genapikey.WatchApiKeysResponse) error) error {
	if scope != EveryonesAPIKeys {
		return watchWhileLoggedIn(ctx, db, dbUser, credential, send, func(_ context.Context, current *user.DBUser) (*genapikey.WatchApiKeysResponse, error) {
			return makeAPIKeysResponse(*current), nil
		})
	}
	return watchWhileLoggedIn(ctx, db, dbUser, credential, send, func(ctx context.Context, current *user.DBUser) (*genapikey.WatchApiKeysResponse, error) {
		if !current.HasPrivileges(genuser.Privileges_ADMIN) {
			return nil, status.Error(codes.PermissionDenied, "Only admins can do this")
		}
		owners, problem := repository.GetUsersWithAPIKeys(ctx, db)
		if problem != nil {
			return nil, status.Error(codes.Unavailable, problem.GetMessage())
		}
		return makeAPIKeysResponse(owners...), nil
	}, user.Collection)
}

// makeAPIKeysResponse converts the API keys of these users to a response, in the same
// order. New ones are always added at the end, so the oldest of a user is first.
func makeAPIKeysResponse(owners ...user.DBUser) *genapikey.WatchApiKeysResponse {
	response := &genapikey.WatchApiKeysResponse{}
	for _, owner := range owners {
		for _, key := range owner.APIKeys {
			response.ApiKeys = append(response.ApiKeys, key.ToProto(&owner))
		}
	}
	return response
}

// SvcPauseAPIKey stops an API key from working, until it's resumed.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - scope: Which ones they can pause
//   - req: Request from the client
//
// # Returns
//
//   - *genapikey.PauseApiKeyResponse: Never nil. Problems are safe to send to the client.
func SvcPauseAPIKey(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope, req *genapikey.PauseApiKeyRequest) *genapikey.PauseApiKeyResponse {
	key, problem := setAPIKeyState(ctx, db, dbUser, scope, req.GetApiKeyUuid(), genapikey.ApiKeyState_PAUSED)
	if problem != nil {
		return &genapikey.PauseApiKeyResponse{Result: &genapikey.PauseApiKeyResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	return &genapikey.PauseApiKeyResponse{Result: &genapikey.PauseApiKeyResponse_ApiKey{ApiKey: key}}
}

// SvcResumeAPIKey lets a paused API key work again. An expired one still doesn't.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - scope: Which ones they can resume
//   - req: Request from the client
//
// # Returns
//
//   - *genapikey.ResumeApiKeyResponse: Never nil. Problems are safe to send to the client.
func SvcResumeAPIKey(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope, req *genapikey.ResumeApiKeyRequest) *genapikey.ResumeApiKeyResponse {
	key, problem := setAPIKeyState(ctx, db, dbUser, scope, req.GetApiKeyUuid(), genapikey.ApiKeyState_ACTIVE)
	if problem != nil {
		return &genapikey.ResumeApiKeyResponse{Result: &genapikey.ResumeApiKeyResponse_Problems{Problems: util.ProblemToProblemList(problem)}}
	}
	return &genapikey.ResumeApiKeyResponse{Result: &genapikey.ResumeApiKeyResponse_ApiKey{ApiKey: key}}
}

// setAPIKeyState changes the state of the API key in a request, see SvcPauseAPIKey and
// SvcResumeAPIKey.
//
// # Returns
//
//   - *genapikey.ApiKey: After the change. Nil if there was a problem.
//   - *genutil.Problem: Safe to send to the client. Nil if it's in this state now.
func setAPIKeyState(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope, id string, state genapikey.ApiKeyState) (*genapikey.ApiKey, *genutil.Problem) {
	apiKeyUUID, problem := parseUUID(genutil.Field_API_KEY_UUID, id)
	if problem != nil {
		return nil, problem
	}
	owner, problem := repository.SetAPIKeyState(ctx, db, scope.owner(dbUser), apiKeyUUID, state)
	if problem != nil {
		return nil, problem
	}
	log.Info("User %s changed API key %s of %s to %s", dbUser.Username, apiKeyUUID, owner.Username, state)
	return owner.FindAPIKey(apiKeyUUID).ToProto(owner), nil
}

// SvcPauseAllAPIKeys pauses every API key that the user can touch.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - scope: Which ones to pause
//
// # Returns
//
//   - *genapikey.PauseAllApiKeysResponse: Never nil. The problem is safe to send to the client.
func SvcPauseAllAPIKeys(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope) *genapikey.PauseAllApiKeysResponse {
	problem := repository.PauseAllAPIKeys(ctx, db, scope.owner(dbUser))
	if problem == nil {
		log.Info("User %s paused all the API keys of %s", dbUser.Username, scope.describe(dbUser))
	}
	return &genapikey.PauseAllApiKeysResponse{Problem: problem}
}

// SvcDeleteAPIKey deletes an API key.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - scope: Which ones they can delete
//   - req: Request from the client
//
// # Returns
//
//   - *genapikey.DeleteApiKeyResponse: Never nil. The problem is safe to send to the client.
func SvcDeleteAPIKey(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope, req *genapikey.DeleteApiKeyRequest) *genapikey.DeleteApiKeyResponse {
	apiKeyUUID, problem := parseUUID(genutil.Field_API_KEY_UUID, req.GetApiKeyUuid())
	if problem != nil {
		return &genapikey.DeleteApiKeyResponse{Problem: problem}
	}
	owner, problem := repository.DeleteAPIKey(ctx, db, scope.owner(dbUser), apiKeyUUID)
	if problem != nil {
		return &genapikey.DeleteApiKeyResponse{Problem: problem}
	}
	log.Info("User %s deleted API key %s of %s", dbUser.Username, apiKeyUUID, owner.Username)
	return &genapikey.DeleteApiKeyResponse{}
}

// SvcDeleteAllAPIKeys deletes every API key that the user can touch.
//
// # Parameters
//
//   - ctx: Context of the request
//   - db: DB Client
//   - dbUser: The user who made the request
//   - scope: Which ones to delete
//
// # Returns
//
//   - *genapikey.DeleteAllApiKeysResponse: Never nil. The problem is safe to send to the client.
func SvcDeleteAllAPIKeys(ctx context.Context, db *mongo.Database, dbUser *user.DBUser, scope APIKeyScope) *genapikey.DeleteAllApiKeysResponse {
	problem := repository.DeleteAllAPIKeys(ctx, db, scope.owner(dbUser))
	if problem == nil {
		log.Info("User %s deleted all the API keys of %s", dbUser.Username, scope.describe(dbUser))
	}
	return &genapikey.DeleteAllApiKeysResponse{Problem: problem}
}

// describe is whose API keys these are, for the logs
func (s APIKeyScope) describe(dbUser *user.DBUser) string {
	if s == EveryonesAPIKeys {
		return "everyone"
	}
	return dbUser.Username
}
