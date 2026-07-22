package ratelimiter

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimiter defines the interface for rate limiting implementations.
type RateLimiter interface {
	// Allow checks if a request identified by key is allowed.
	// Returns true if allowed, false if rate limited.
	Allow(ctx context.Context, key string) (bool, error)

	// AllowDetailed behaves like Allow but also reports the remaining token
	// count and, when the request is denied, when the caller should retry.
	// Callers use this to populate accurate rate-limit response headers
	// instead of guessing.
	AllowDetailed(ctx context.Context, key string) (*Result, error)
}

// Result holds detailed rate limit state for response headers.
type Result struct {
	Allowed   bool
	Remaining int
	RetryAt   time.Time
}

// RedisTokenBucket implements a distributed token bucket algorithm using Redis.
// It uses a Lua script for atomic token bucket operations.
type RedisTokenBucket struct {
	client *redis.Client
	rate   float64 // tokens added per second
	burst  int     // maximum tokens (bucket capacity)
	prefix string  // key prefix in Redis
}

// NewRedisTokenBucket creates a new Redis-backed token bucket rate limiter.
func NewRedisTokenBucket(client *redis.Client, rate float64, burst int) *RedisTokenBucket {
	return &RedisTokenBucket{
		client: client,
		rate:   rate,
		burst:  burst,
		prefix: "ratelimit",
	}
}

// tokenBucketScript is an atomic Lua script that implements the token bucket algorithm.
// It stores two fields per key:
//   - tokens: current number of tokens in the bucket
//   - last_refill: timestamp of the last refill
//
// The script atomically refills tokens based on elapsed time and attempts to consume one.
var tokenBucketScript = redis.NewScript(`
local key = KEYS[1]
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])

local data = redis.call('HMGET', key, 'tokens', 'last_refill')
local tokens = tonumber(data[1])
local last_refill = tonumber(data[2])

-- Initialize bucket if it doesn't exist
if tokens == nil then
    tokens = burst
    last_refill = now
end

-- Calculate tokens to add based on elapsed time
local elapsed = now - last_refill
local new_tokens = elapsed * rate
tokens = math.min(burst, tokens + new_tokens)

-- Try to consume one token
local allowed = 0
local remaining = 0

if tokens >= 1 then
    tokens = tokens - 1
    allowed = 1
end

remaining = math.floor(tokens)

-- Update state
redis.call('HMSET', key, 'tokens', tokens, 'last_refill', now)
redis.call('EXPIRE', key, ttl)

return {allowed, remaining}
`)

// Allow checks if the request identified by key should be allowed.
func (r *RedisTokenBucket) Allow(ctx context.Context, key string) (bool, error) {
	fullKey := fmt.Sprintf("%s:%s", r.prefix, key)
	now := float64(time.Now().UnixMicro()) / 1e6 // microsecond precision as float seconds
	ttl := int(float64(r.burst)/r.rate) + 10     // TTL = time to refill full bucket + buffer

	result, err := tokenBucketScript.Run(ctx, r.client, []string{fullKey}, r.rate, r.burst, now, ttl).Int64Slice()
	if err != nil {
		return false, fmt.Errorf("rate limiter script error: %w", err)
	}

	allowed := result[0] == 1
	return allowed, nil
}

// AllowDetailed returns detailed rate limit information including remaining tokens.
func (r *RedisTokenBucket) AllowDetailed(ctx context.Context, key string) (*Result, error) {
	fullKey := fmt.Sprintf("%s:%s", r.prefix, key)
	now := float64(time.Now().UnixMicro()) / 1e6
	ttl := int(float64(r.burst)/r.rate) + 10

	result, err := tokenBucketScript.Run(ctx, r.client, []string{fullKey}, r.rate, r.burst, now, ttl).Int64Slice()
	if err != nil {
		return nil, fmt.Errorf("rate limiter script error: %w", err)
	}

	allowed := result[0] == 1
	remaining := int(result[1])

	res := &Result{
		Allowed:   allowed,
		Remaining: remaining,
	}

	if !allowed {
		// Estimate when the next token will be available
		res.RetryAt = time.Now().Add(time.Duration(float64(time.Second) / r.rate))
	}

	return res, nil
}
