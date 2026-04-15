package ratelimiter

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestRedis(t *testing.T) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr, err := miniredis.Run()
	require.NoError(t, err)
	t.Cleanup(mr.Close)

	client := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	return client, mr
}

func TestTokenBucket_AllowsWithinBurst(t *testing.T) {
	client, _ := setupTestRedis(t)
	limiter := NewRedisTokenBucket(client, 10, 5) // 10/sec, burst of 5

	ctx := context.Background()
	key := "test-ip-1"

	// Should allow up to burst size
	for i := 0; i < 5; i++ {
		allowed, err := limiter.Allow(ctx, key)
		require.NoError(t, err)
		assert.True(t, allowed, "request %d should be allowed", i+1)
	}

	// 6th request should be denied (burst exhausted)
	allowed, err := limiter.Allow(ctx, key)
	require.NoError(t, err)
	assert.False(t, allowed, "request beyond burst should be denied")
}

func TestTokenBucket_RefillsOverTime(t *testing.T) {
	client, mr := setupTestRedis(t)
	limiter := NewRedisTokenBucket(client, 10, 5) // 10/sec, burst of 5

	ctx := context.Background()
	key := "test-ip-2"

	// Exhaust all tokens
	for i := 0; i < 5; i++ {
		_, err := limiter.Allow(ctx, key)
		require.NoError(t, err)
	}

	// Verify exhausted
	allowed, err := limiter.Allow(ctx, key)
	require.NoError(t, err)
	assert.False(t, allowed)

	// Fast-forward time by 1 second — should refill 10 tokens (capped at burst=5)
	mr.FastForward(1 * time.Second)
	// Miniredis fast-forward doesn't affect our Lua script's time calculation
	// So we need to wait a bit for real time to pass for the token refill
	time.Sleep(600 * time.Millisecond) // Wait for ~6 tokens to refill at 10/sec

	allowed, err = limiter.Allow(ctx, key)
	require.NoError(t, err)
	assert.True(t, allowed, "should be allowed after token refill")
}

func TestTokenBucket_PerKeyIsolation(t *testing.T) {
	client, _ := setupTestRedis(t)
	limiter := NewRedisTokenBucket(client, 10, 2) // 10/sec, burst of 2

	ctx := context.Background()

	// Exhaust key1
	for i := 0; i < 2; i++ {
		_, err := limiter.Allow(ctx, "key1")
		require.NoError(t, err)
	}
	allowed, err := limiter.Allow(ctx, "key1")
	require.NoError(t, err)
	assert.False(t, allowed, "key1 should be exhausted")

	// key2 should still be available
	allowed, err = limiter.Allow(ctx, "key2")
	require.NoError(t, err)
	assert.True(t, allowed, "key2 should not be affected by key1")
}

func TestTokenBucket_AllowDetailed(t *testing.T) {
	client, _ := setupTestRedis(t)
	limiter := NewRedisTokenBucket(client, 10, 3) // burst of 3

	ctx := context.Background()
	key := "test-detailed"

	result, err := limiter.AllowDetailed(ctx, key)
	require.NoError(t, err)
	assert.True(t, result.Allowed)
	assert.Equal(t, 2, result.Remaining) // 3 - 1 = 2

	// Consume remaining
	limiter.Allow(ctx, key)
	limiter.Allow(ctx, key)

	result, err = limiter.AllowDetailed(ctx, key)
	require.NoError(t, err)
	assert.False(t, result.Allowed)
	assert.Equal(t, 0, result.Remaining)
	assert.False(t, result.RetryAt.IsZero(), "should have retry time set")
}
