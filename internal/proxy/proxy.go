package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/sohamdebmajumder/api-gateway/internal/config"
	"github.com/sohamdebmajumder/api-gateway/internal/middleware"
)

// Handler wraps an httputil.ReverseProxy with retry logic and error handling.
type Handler struct {
	target     *url.URL
	proxy      *httputil.ReverseProxy
	routeCfg   config.RouteConfig
	log        zerolog.Logger
	maxRetries int
	retryDelay time.Duration
	cb         *CircuitBreaker
}

// NewHandler creates a new reverse proxy handler for a given target URL.
func NewHandler(routeCfg config.RouteConfig, log zerolog.Logger) (*Handler, error) {
	target, err := url.Parse(routeCfg.Target)
	if err != nil {
		return nil, fmt.Errorf("invalid target URL %q: %w", routeCfg.Target, err)
	}

	h := &Handler{
		target:     target,
		routeCfg:   routeCfg,
		log:        log.With().Str("target", routeCfg.Target).Logger(),
		maxRetries: 2,
		retryDelay: 100 * time.Millisecond,
	}

	// Create the reverse proxy
	h.proxy = &httputil.ReverseProxy{
		Director:     h.director,
		Transport:    h.buildTransport(),
		ErrorHandler: h.errorHandler,
	}

	// Set up circuit breaker if configured
	if routeCfg.CircuitBreaker.MaxRequests > 0 {
		h.cb = NewCircuitBreaker(
			routeCfg.Path,
			routeCfg.CircuitBreaker,
			log,
		)
	}

	return h, nil
}

// director modifies the outgoing proxy request.
// It rewrites the URL to point to the target backend while preserving
// headers, query params, and body.
func (h *Handler) director(req *http.Request) {
	// Preserve the original host header for logging
	req.Header.Set("X-Forwarded-Host", req.Host)
	req.Header.Set("X-Forwarded-Proto", "http")

	// Rewrite URL to target
	req.URL.Scheme = h.target.Scheme
	req.URL.Host = h.target.Host
	req.Host = h.target.Host

	// Strip path prefix if configured
	if h.routeCfg.StripPrefix {
		originalPath := req.URL.Path
		req.URL.Path = stripPrefix(originalPath, h.routeCfg.Path)
		if req.URL.RawPath != "" {
			req.URL.RawPath = stripPrefix(req.URL.RawPath, h.routeCfg.Path)
		}
	}

	// Ensure path starts with /
	if req.URL.Path == "" {
		req.URL.Path = "/"
	}

	// Remove hop-by-hop headers (handled by ReverseProxy, but be explicit)
	req.Header.Del("Connection")
	req.Header.Del("Keep-Alive")
	req.Header.Del("Proxy-Authenticate")
	req.Header.Del("Proxy-Authorization")
	req.Header.Del("Te")
	req.Header.Del("Trailers")
	req.Header.Del("Transfer-Encoding")
	req.Header.Del("Upgrade")
}

// errorHandler handles proxy errors (connection failures, timeouts, etc.)
func (h *Handler) errorHandler(w http.ResponseWriter, r *http.Request, err error) {
	if probe, ok := w.(*probeResponseWriter); ok {
		probe.proxyErr = err
	}

	requestID := middleware.GetRequestID(r.Context())
	h.log.Error().
		Err(err).
		Str("request_id", requestID).
		Str("method", r.Method).
		Str("path", r.URL.Path).
		Msg("proxy error")

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, `{"error":"bad gateway","message":"upstream service unavailable","request_id":"%s"}`, requestID)
}

// ServeHTTP implements http.Handler with circuit breaker and retry logic.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// If circuit breaker is configured, execute through it
	if h.cb != nil {
		h.cb.Execute(w, r, func(w http.ResponseWriter, r *http.Request) {
			h.serveWithRetry(w, r)
		})
		return
	}

	h.serveWithRetry(w, r)
}

// serveWithRetry wraps the proxy with basic retry logic.
// Only retries on connection errors (not on successful HTTP error responses).
func (h *Handler) serveWithRetry(w http.ResponseWriter, r *http.Request) {
	// For non-idempotent methods, don't retry
	if !isIdempotent(r.Method) {
		h.proxy.ServeHTTP(w, r)
		return
	}

	// Use a probe response writer for retries
	for attempt := 0; attempt <= h.maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(h.retryDelay * time.Duration(attempt)) // simple linear backoff
			h.log.Debug().
				Int("attempt", attempt+1).
				Str("request_id", middleware.GetRequestID(r.Context())).
				Msg("retrying request")
		}

		// On the last attempt, use the real response writer
		if attempt == h.maxRetries {
			h.proxy.ServeHTTP(w, r)
			return
		}

		// Use a probe to check if the upstream responds
		probe := newProbeResponseWriter()
		h.proxy.ServeHTTP(probe, r)

		if isTimeoutError(probe.proxyErr) {
			probe.writeTo(w)
			return
		}

		// If the response is not a retryable error, write it to the real writer
		if !isRetryableStatus(probe.statusCode) {
			probe.writeTo(w)
			return
		}

		h.log.Warn().
			Int("status", probe.statusCode).
			Int("attempt", attempt+1).
			Str("request_id", middleware.GetRequestID(r.Context())).
			Msg("retryable error from upstream")
	}
}

// buildTransport creates a custom http.Transport with sensible defaults for proxying.
func (h *Handler) buildTransport() *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		MaxConnsPerHost:       50,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
}

// stripPrefix removes the route prefix from the request path.
func stripPrefix(path, prefix string) string {
	stripped := strings.TrimPrefix(path, prefix)
	if stripped == "" {
		return "/"
	}
	if !strings.HasPrefix(stripped, "/") {
		stripped = "/" + stripped
	}
	return stripped
}

// isIdempotent returns true if the HTTP method is safe to retry.
func isIdempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

// isRetryableStatus returns true for HTTP status codes that indicate a temporary upstream failure.
func isRetryableStatus(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// probeResponseWriter captures the response for retry decisions.
type probeResponseWriter struct {
	statusCode int
	header     http.Header
	body       []byte
	proxyErr   error
}

func newProbeResponseWriter() *probeResponseWriter {
	return &probeResponseWriter{
		statusCode: http.StatusOK,
		header:     make(http.Header),
	}
}

func (p *probeResponseWriter) Header() http.Header {
	return p.header
}

func (p *probeResponseWriter) WriteHeader(code int) {
	p.statusCode = code
}

func (p *probeResponseWriter) Write(b []byte) (int, error) {
	p.body = append(p.body, b...)
	return len(b), nil
}

// writeTo copies the captured response to the real response writer.
func (p *probeResponseWriter) writeTo(w http.ResponseWriter) {
	for key, values := range p.header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(p.statusCode)
	w.Write(p.body)
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}

	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
