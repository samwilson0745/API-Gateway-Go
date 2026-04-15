package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
)

const (
	testSecret = "test-secret-key-256-bits-long-xx"
	testIssuer = "test-issuer"
)

func TestAuthMiddleware_ValidToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	// Generate a valid token
	tokenStr, err := auth.GenerateToken(testSecret, testIssuer, "user-42", "user@test.com", "admin", time.Hour)
	require.NoError(t, err)

	// Handler that checks injected headers
	var capturedUserID, capturedEmail, capturedRole string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUserID = r.Header.Get("X-User-ID")
		capturedEmail = r.Header.Get("X-User-Email")
		capturedRole = r.Header.Get("X-User-Role")
		w.WriteHeader(http.StatusOK)
	})

	handler := am.Handler()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	req.Header.Set("Authorization", "Bearer "+tokenStr)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "user-42", capturedUserID)
	assert.Equal(t, "user@test.com", capturedEmail)
	assert.Equal(t, "admin", capturedRole)
}

func TestAuthMiddleware_MissingToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be called")
	})

	handler := am.Handler()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	var body map[string]string
	err := json.NewDecoder(rec.Body).Decode(&body)
	require.NoError(t, err)
	assert.Equal(t, "unauthorized", body["error"])
	assert.Contains(t, body["message"], "missing")
}

func TestAuthMiddleware_ExpiredToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	tokenStr, err := auth.GenerateToken(testSecret, testIssuer, "user-42", "user@test.com", "admin", -time.Hour)
	require.NoError(t, err)

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be called")
	})

	handler := am.Handler()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	req.Header.Set("Authorization", "Bearer "+tokenStr)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	var body map[string]string
	err = json.NewDecoder(rec.Body).Decode(&body)
	require.NoError(t, err)
	assert.Contains(t, body["message"], "expired")
}

func TestAuthMiddleware_InvalidToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not be called")
	})

	handler := am.Handler()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	req.Header.Set("Authorization", "Bearer invalid.jwt.token")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAuthMiddleware_OptionalAuth_NoToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	called := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		// Should not have user headers
		assert.Empty(t, r.Header.Get("X-User-ID"))
		w.WriteHeader(http.StatusOK)
	})

	handler := am.OptionalAuth()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestAuthMiddleware_OptionalAuth_ValidToken(t *testing.T) {
	validator := auth.NewJWTValidator(testSecret, testIssuer)
	log := zerolog.Nop()
	am := NewAuthMiddleware(validator, log)

	tokenStr, err := auth.GenerateToken(testSecret, testIssuer, "user-99", "opt@test.com", "viewer", time.Hour)
	require.NoError(t, err)

	var capturedUserID string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUserID = r.Header.Get("X-User-ID")
		w.WriteHeader(http.StatusOK)
	})

	handler := am.OptionalAuth()(inner)

	req := httptest.NewRequest("GET", "/api/test", nil)
	req.Header.Set("Authorization", "Bearer "+tokenStr)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "user-99", capturedUserID)
}

func TestRequestID_GeneratesNew(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := GetRequestID(r.Context())
		assert.NotEmpty(t, id)
		w.WriteHeader(http.StatusOK)
	})

	handler := RequestID(inner)

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.NotEmpty(t, rec.Header().Get(RequestIDHeader))
}

func TestRequestID_PreservesExisting(t *testing.T) {
	existingID := "my-custom-request-id"

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := GetRequestID(r.Context())
		assert.Equal(t, existingID, id)
		w.WriteHeader(http.StatusOK)
	})

	handler := RequestID(inner)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(RequestIDHeader, existingID)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, existingID, rec.Header().Get(RequestIDHeader))
}

func TestRecovery_CatchesPanic(t *testing.T) {
	log := zerolog.Nop()

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("something went wrong!")
	})

	handler := Recovery(log)(inner)

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	// Should not panic
	assert.NotPanics(t, func() {
		handler.ServeHTTP(rec, req)
	})

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}
