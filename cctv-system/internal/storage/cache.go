package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Cache wraps Redis for the CCTV application.
type Cache struct {
	client *redis.Client
	log    *zap.Logger
}

// NewCache connects to Redis and verifies the connection.
func NewCache(cfg config.RedisConfig) (*Cache, error) {
	log := utils.Named("storage.cache")

	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("cache: redis ping: %w", err)
	}

	log.Info("redis connected", zap.String("addr", cfg.Addr))
	return &Cache{client: client, log: log}, nil
}

// Close closes the Redis client.
func (c *Cache) Close() error {
	return c.client.Close()
}

// ---------------------------------------------------------------------------
// Generic helpers
// ---------------------------------------------------------------------------

// SetJSON serialises v as JSON and stores it with the given TTL.
func (c *Cache) SetJSON(ctx context.Context, key string, v any, ttl time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("cache: marshal %s: %w", key, err)
	}
	if err := c.client.Set(ctx, key, b, ttl).Err(); err != nil {
		return fmt.Errorf("cache: set %s: %w", key, err)
	}
	return nil
}

// GetJSON retrieves and unmarshals a JSON value. Returns (false, nil) when the
// key does not exist.
func (c *Cache) GetJSON(ctx context.Context, key string, dst any) (bool, error) {
	b, err := c.client.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cache: get %s: %w", key, err)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return false, fmt.Errorf("cache: unmarshal %s: %w", key, err)
	}
	return true, nil
}

// Del removes one or more keys.
func (c *Cache) Del(ctx context.Context, keys ...string) error {
	return c.client.Del(ctx, keys...).Err()
}

// Incr atomically increments an integer counter and returns the new value.
func (c *Cache) Incr(ctx context.Context, key string) (int64, error) {
	return c.client.Incr(ctx, key).Result()
}

// Expire sets a TTL on an existing key.
func (c *Cache) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return c.client.Expire(ctx, key, ttl).Err()
}

// ---------------------------------------------------------------------------
// Application-specific helpers
// ---------------------------------------------------------------------------

const (
	keyCameraStatus = "cctv:camera:status:%s"
	keyRateLimit    = "cctv:ratelimit:%s:%s" // user_id:action
	keySession      = "cctv:session:%s"      // token
	keyMotionCooldown = "cctv:motion:cooldown:%s" // camera_id
)

// SetCameraStatus caches a camera status snapshot for quick API reads.
func (c *Cache) SetCameraStatus(ctx context.Context, cameraID string, status any) error {
	key := fmt.Sprintf(keyCameraStatus, cameraID)
	return c.SetJSON(ctx, key, status, 60*time.Second)
}

// GetCameraStatus retrieves a cached camera status.
func (c *Cache) GetCameraStatus(ctx context.Context, cameraID string, dst any) (bool, error) {
	key := fmt.Sprintf(keyCameraStatus, cameraID)
	return c.GetJSON(ctx, key, dst)
}

// CheckRateLimit returns true if the action is within the allowed rate,
// incrementing the counter. limit is the max allowed calls per window.
func (c *Cache) CheckRateLimit(ctx context.Context, userID, action string, limit int64, window time.Duration) (bool, error) {
	key := fmt.Sprintf(keyRateLimit, userID, action)
	count, err := c.Incr(ctx, key)
	if err != nil {
		return true, err // fail open on Redis error
	}
	if count == 1 {
		// First hit in this window; set expiry.
		_ = c.Expire(ctx, key, window)
	}
	return count <= limit, nil
}

// StoreSession stores a session token with the given TTL.
func (c *Cache) StoreSession(ctx context.Context, token string, userID int64, ttl time.Duration) error {
	key := fmt.Sprintf(keySession, token)
	return c.SetJSON(ctx, key, map[string]any{"user_id": userID}, ttl)
}

// GetSession retrieves the user ID for a session token.
// Returns (0, nil) when the session does not exist.
func (c *Cache) GetSession(ctx context.Context, token string) (int64, error) {
	key := fmt.Sprintf(keySession, token)
	var payload struct {
		UserID int64 `json:"user_id"`
	}
	found, err := c.GetJSON(ctx, key, &payload)
	if !found || err != nil {
		return 0, err
	}
	return payload.UserID, nil
}

// DeleteSession invalidates a session token.
func (c *Cache) DeleteSession(ctx context.Context, token string) error {
	return c.Del(ctx, fmt.Sprintf(keySession, token))
}

// SetMotionCooldown prevents duplicate motion alerts for the cooldown duration.
func (c *Cache) SetMotionCooldown(ctx context.Context, cameraID string, cooldown time.Duration) error {
	key := fmt.Sprintf(keyMotionCooldown, cameraID)
	return c.client.Set(ctx, key, 1, cooldown).Err()
}

// IsMotionCooldownActive returns true if a cooldown is currently set.
func (c *Cache) IsMotionCooldownActive(ctx context.Context, cameraID string) (bool, error) {
	key := fmt.Sprintf(keyMotionCooldown, cameraID)
	err := c.client.Get(ctx, key).Err()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
