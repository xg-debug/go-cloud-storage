package application

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
)

const DefaultIdentityCacheTTL = 15 * time.Minute

// IdentitySnapshot caches the minimal user identity fields needed on every authenticated request.
type IdentitySnapshot struct {
	CredentialVersion string `json:"v"`
	RootFolderID      string `json:"r"`
}

// IdentityCache caches IdentitySnapshot by user ID to avoid hitting MySQL on every protected request.
type IdentityCache interface {
	Get(ctx context.Context, userID int) (IdentitySnapshot, bool, error)
	Set(ctx context.Context, userID int, snap IdentitySnapshot, ttl time.Duration) error
	Delete(ctx context.Context, userID int) error
}

type redisIdentityCache struct {
	client *redis.Client
}

// NewRedisIdentityCache returns a Redis-backed IdentityCache.
func NewRedisIdentityCache(client *redis.Client) IdentityCache {
	if client == nil {
		return nil
	}
	return &redisIdentityCache{client: client}
}

func identityCacheKey(userID int) string {
	return fmt.Sprintf("auth:identity:%d", userID)
}

func (c *redisIdentityCache) Get(ctx context.Context, userID int) (IdentitySnapshot, bool, error) {
	if c == nil || c.client == nil || userID <= 0 {
		return IdentitySnapshot{}, false, nil
	}
	raw, err := c.client.Get(ctx, identityCacheKey(userID)).Result()
	if err == redis.Nil {
		return IdentitySnapshot{}, false, nil
	}
	if err != nil {
		return IdentitySnapshot{}, false, err
	}
	var snap IdentitySnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil || snap.CredentialVersion == "" {
		return IdentitySnapshot{}, false, nil
	}
	return snap, true, nil
}

func (c *redisIdentityCache) Set(ctx context.Context, userID int, snap IdentitySnapshot, ttl time.Duration) error {
	if c == nil || c.client == nil || userID <= 0 || snap.CredentialVersion == "" {
		return nil
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, identityCacheKey(userID), data, ttl).Err()
}

func (c *redisIdentityCache) Delete(ctx context.Context, userID int) error {
	if c == nil || c.client == nil || userID <= 0 {
		return nil
	}
	return c.client.Del(ctx, identityCacheKey(userID)).Err()
}
