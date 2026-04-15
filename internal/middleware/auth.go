package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/rs/zerolog"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
)

type userIDKey struct{}

// AuthMiddleware validates JWT tokens and injects user context into requests.
type AuthMiddleware struct {
	validator *auth.JWTValidator
	log       zerolog.Logger
}

// NewAuthMiddleware creates a new JWT authentication middleware.
func NewAuthMiddleware(validator *auth.JWTValidator, log zerolog.Logger) *AuthMiddleware {
	return &AuthMiddleware{
		validator: validator,
		log:       log,
	}
}

// Handler returns the HTTP middleware function for JWT authentication.
// It extracts the Bearer token, validates it, and injects user context headers.
func (am *AuthMiddleware) Handler() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr := extractBearerToken(r)

			claims, err := am.validator.Validate(tokenStr)
			if err != nil {
				am.log.Warn().
					Err(err).
					Str("request_id", GetRequestID(r.Context())).
					Str("path", r.URL.Path).
					Msg("authentication failed")

				status := http.StatusUnauthorized
				message := "authentication required"

				switch {
				case err == auth.ErrTokenMissing:
					message = "authorization header is missing"
				case err == auth.ErrTokenExpired:
					message = "token has expired"
				default:
					message = "invalid authentication token"
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(map[string]string{
					"error":   "unauthorized",
					"message": message,
				})
				return
			}

			// Inject user context into request headers for downstream services
			r.Header.Set("X-User-ID", claims.UserID)
			r.Header.Set("X-User-Email", claims.Email)
			r.Header.Set("X-User-Role", claims.Role)

			// Store user ID in context for rate limiter
			ctx := context.WithValue(r.Context(), userIDKey{}, claims.UserID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalAuth creates a middleware that attempts to authenticate but does not
// block the request if no token is provided. If a valid token is present,
// user context is injected.
func (am *AuthMiddleware) OptionalAuth() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr := extractBearerToken(r)
			if tokenStr == "" {
				next.ServeHTTP(w, r)
				return
			}

			claims, err := am.validator.Validate(tokenStr)
			if err != nil {
				// Token present but invalid — log but don't block
				am.log.Debug().
					Err(err).
					Str("request_id", GetRequestID(r.Context())).
					Msg("optional auth: invalid token ignored")
				next.ServeHTTP(w, r)
				return
			}

			r.Header.Set("X-User-ID", claims.UserID)
			r.Header.Set("X-User-Email", claims.Email)
			r.Header.Set("X-User-Role", claims.Role)

			ctx := context.WithValue(r.Context(), userIDKey{}, claims.UserID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// GetUserID retrieves the authenticated user ID from the request context.
func GetUserID(ctx context.Context) string {
	if id, ok := ctx.Value(userIDKey{}).(string); ok {
		return id
	}
	return ""
}

// extractBearerToken extracts the token from the Authorization header.
func extractBearerToken(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return ""
	}

	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}

	return strings.TrimSpace(parts[1])
}
