package router

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
	"github.com/sohamdebmajumder/api-gateway/internal/config"
)

func TestRouter_HealthEndpoint(t *testing.T) {
	r, err := New(Dependencies{
		Logger:       zerolog.Nop(),
		JWTValidator: auth.NewJWTValidator("secret", "issuer"),
		Config:       &config.GatewayConfig{},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"status":"healthy"}`, rec.Body.String())
	assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))
}

func TestRouter_ProtectedRoute_RejectsMissingToken(t *testing.T) {
	cfg := &config.GatewayConfig{
		Routes: []config.RouteConfig{
			{
				Path:         "/api/users",
				Target:       "http://example.invalid",
				AuthRequired: true,
				Methods:      []string{http.MethodGet},
			},
		},
	}

	r, err := New(Dependencies{
		Logger:       zerolog.Nop(),
		JWTValidator: auth.NewJWTValidator("secret", "issuer"),
		Config:       cfg,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.JSONEq(t, `{"error":"unauthorized","message":"authorization header is missing"}`, rec.Body.String())
	assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))
}

func TestRouter_ProtectedRoute_AllowsValidTokenThroughMiddleware(t *testing.T) {
	token, err := auth.GenerateToken("secret", "issuer", "user-123", "user@example.com", "member", time.Hour)
	require.NoError(t, err)

	cfg := &config.GatewayConfig{
		Routes: []config.RouteConfig{
			{
				Path:         "/api/users",
				Target:       "http://127.0.0.1:1",
				AuthRequired: true,
				Methods:      []string{http.MethodGet},
			},
		},
	}

	r, err := New(Dependencies{
		Logger:       zerolog.Nop(),
		JWTValidator: auth.NewJWTValidator("secret", "issuer"),
		Config:       cfg,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))
}
