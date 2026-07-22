package middleware

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/sohamdebmajumder/api-gateway/internal/ratelimiter"
)

// RateLimiterMiddleware wraps a rate limiter and returns appropriate HTTP responses
// when the rate limit is exceeded.
type RateLimiterMiddleware struct {
	limiter ratelimiter.RateLimiter
	log     zerolog.Logger
}

// NewRateLimiterMiddleware creates a new rate limiting middleware.
func NewRateLimiterMiddleware(limiter ratelimiter.RateLimiter, log zerolog.Logger) *RateLimiterMiddleware {
	return &RateLimiterMiddleware{
		limiter: limiter,
		log:     log,
	}
}

// Handler returns the HTTP middleware function.
// It extracts the client key (user ID if authenticated, otherwise IP) and checks
// the rate limiter. Returns 429 Too Many Requests when the limit is exceeded.
func (rl *RateLimiterMiddleware) Handler() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := rl.extractKey(r)

			result, err := rl.limiter.AllowDetailed(r.Context(), key)
			if err != nil {
				// If rate limiter fails, log and allow the request (fail-open)
				rl.log.Error().
					Err(err).
					Str("key", key).
					Str("request_id", GetRequestID(r.Context())).
					Msg("rate limiter error, allowing request")
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(result.Remaining))

			if !result.Allowed {
				retryAfter := int(time.Until(result.RetryAt).Seconds())
				if retryAfter < 1 {
					retryAfter = 1
				}

				rl.log.Warn().
					Str("key", key).
					Str("request_id", GetRequestID(r.Context())).
					Str("path", r.URL.Path).
					Msg("rate limit exceeded")

				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				w.WriteHeader(http.StatusTooManyRequests)
				json.NewEncoder(w).Encode(map[string]string{
					"error":   "rate limit exceeded",
					"message": "too many requests, please try again later",
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// extractKey determines the rate limit key for a request.
// Uses the authenticated user ID if available, otherwise falls back to client IP.
func (rl *RateLimiterMiddleware) extractKey(r *http.Request) string {
	// Check if user is authenticated (JWT claims in context)
	if userID := GetUserID(r.Context()); userID != "" {
		return fmt.Sprintf("user:%s", userID)
	}

	// Fall back to client IP
	return fmt.Sprintf("ip:%s", extractClientIP(r))
}

// extractClientIP gets the real client IP from the request,
// checking X-Forwarded-For and X-Real-IP headers first.
func extractClientIP(r *http.Request) string {
	// Check X-Forwarded-For header (may contain multiple IPs)
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}

	// Check X-Real-IP header
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}

	// Fall back to RemoteAddr
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}
