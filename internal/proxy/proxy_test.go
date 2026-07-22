package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sohamdebmajumder/api-gateway/internal/config"
)

func TestProxy_ForwardsHeaders(t *testing.T) {
	// Create a mock backend that echoes request details
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]interface{}{
			"method":        r.Method,
			"path":          r.URL.Path,
			"query":         r.URL.RawQuery,
			"x_user_id":     r.Header.Get("X-User-ID"),
			"x_request_id":  r.Header.Get("X-Request-ID"),
			"custom_header": r.Header.Get("X-Custom"),
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer backend.Close()

	routeCfg := config.RouteConfig{
		Path:        "/api/users",
		Target:      backend.URL,
		StripPrefix: true,
		Methods:     []string{"GET"},
	}

	log := zerolog.Nop()
	handler, err := NewHandler(routeCfg, log)
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/api/users/42?include=profile", nil)
	req.Header.Set("X-User-ID", "user-123")
	req.Header.Set("X-Request-ID", "req-abc")
	req.Header.Set("X-Custom", "custom-value")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	var resp map[string]interface{}
	err = json.NewDecoder(rec.Body).Decode(&resp)
	require.NoError(t, err)

	assert.Equal(t, "GET", resp["method"])
	assert.Equal(t, "/42", resp["path"]) // prefix stripped
	assert.Equal(t, "include=profile", resp["query"])
	assert.Equal(t, "user-123", resp["x_user_id"])
	assert.Equal(t, "req-abc", resp["x_request_id"])
	assert.Equal(t, "custom-value", resp["custom_header"])
}

func TestProxy_StripPrefix(t *testing.T) {
	tests := []struct {
		name         string
		requestPath  string
		routePath    string
		stripPrefix  bool
		expectedPath string
	}{
		{
			name:         "strips prefix",
			requestPath:  "/api/users/42",
			routePath:    "/api/users",
			stripPrefix:  true,
			expectedPath: "/42",
		},
		{
			name:         "keeps prefix",
			requestPath:  "/api/users/42",
			routePath:    "/api/users",
			stripPrefix:  false,
			expectedPath: "/api/users/42",
		},
		{
			name:         "root path after strip",
			requestPath:  "/api/users",
			routePath:    "/api/users",
			stripPrefix:  true,
			expectedPath: "/",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedPath string
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedPath = r.URL.Path
				w.WriteHeader(http.StatusOK)
			}))
			defer backend.Close()

			routeCfg := config.RouteConfig{
				Path:        tt.routePath,
				Target:      backend.URL,
				StripPrefix: tt.stripPrefix,
			}

			handler, err := NewHandler(routeCfg, zerolog.Nop())
			require.NoError(t, err)

			req := httptest.NewRequest("GET", tt.requestPath, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, tt.expectedPath, capturedPath)
		})
	}
}

func TestProxy_TimeoutHandling(t *testing.T) {
	// Backend that takes too long
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(15 * time.Second)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	routeCfg := config.RouteConfig{
		Path:   "/api/slow",
		Target: backend.URL,
	}

	handler, err := NewHandler(routeCfg, zerolog.Nop())
	require.NoError(t, err)

	req := httptest.NewRequest("GET", "/api/slow", nil)
	rec := httptest.NewRecorder()

	// This should complete due to ResponseHeaderTimeout on the transport
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(rec, req)
		close(done)
	}()

	select {
	case <-done:
		// Should get a bad gateway or timeout error
		assert.True(t, rec.Code >= 500, "expected 5xx status, got %d", rec.Code)
	case <-time.After(12 * time.Second):
		t.Fatal("proxy did not timeout within expected duration")
	}
}

func TestProxy_CircuitBreaker_OpensOnFailures(t *testing.T) {
	requestCount := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer backend.Close()

	routeCfg := config.RouteConfig{
		Path:   "/api/failing",
		Target: backend.URL,
		CircuitBreaker: config.CircuitBreakerConfig{
			MaxRequests: 1,
			Interval:    60 * time.Second,
			Timeout:     5 * time.Second,
		},
	}

	handler, err := NewHandler(routeCfg, zerolog.Nop())
	require.NoError(t, err)

	// Send enough requests to trip the circuit breaker
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest("GET", "/api/failing", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	// The circuit should now be open — next request should get 503
	req := httptest.NewRequest("GET", "/api/failing", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// Backend should have received fewer than 11 requests (circuit opened)
	assert.Less(t, requestCount, 11, "circuit breaker should have prevented some requests")
}

func TestStripPrefix(t *testing.T) {
	tests := []struct {
		path     string
		prefix   string
		expected string
	}{
		{"/api/users/42", "/api/users", "/42"},
		{"/api/users", "/api/users", "/"},
		{"/api/users/", "/api/users", "/"},
		{"/other/path", "/api/users", "/other/path"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			result := stripPrefix(tt.path, tt.prefix)
			assert.Equal(t, tt.expected, result)
		})
	}
}
