package router

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
	"github.com/sohamdebmajumder/api-gateway/internal/config"
	"github.com/sohamdebmajumder/api-gateway/internal/middleware"
	"github.com/sohamdebmajumder/api-gateway/internal/proxy"
	"github.com/sohamdebmajumder/api-gateway/internal/ratelimiter"
)

// Dependencies holds all the injected dependencies needed to build the router.
type Dependencies struct {
	Logger       zerolog.Logger
	JWTValidator *auth.JWTValidator
	RateLimiter  ratelimiter.RateLimiter
	RedisClient  *redis.Client
	Config       *config.GatewayConfig
}

// New creates and configures the chi router with all middleware and routes.
func New(deps Dependencies) (chi.Router, error) {
	r := chi.NewRouter()

	// Global middleware chain (order matters!)
	// 1. Recovery — must be first to catch panics in all downstream middleware
	r.Use(middleware.Recovery(deps.Logger))

	// 2. Request ID — generate/propagate trace IDs
	r.Use(middleware.RequestID)

	// 3. Structured logging — log every request with latency
	r.Use(middleware.Logger(deps.Logger))

	// 4. Prometheus metrics — track request count, latency, in-flight
	metrics := middleware.NewMetrics()
	r.Use(metrics.Handler())

	// ─── Health & utility endpoints ───────────────────────────────────────
	r.Get("/health", healthHandler)
	r.Get("/ready", readyHandler)
	r.Handle("/metrics", promhttp.Handler())

	// ─── Route registration from config ───────────────────────────────────
	for _, route := range deps.Config.Routes {
		if err := registerRoute(r, route, deps); err != nil {
			return nil, err
		}
	}

	deps.Logger.Info().
		Int("route_count", len(deps.Config.Routes)).
		Msg("router initialized with all routes")

	return r, nil
}

// registerRoute sets up a single route with its specific middleware and proxy handler.
func registerRoute(r chi.Router, route config.RouteConfig, deps Dependencies) error {
	// Create the proxy handler for this backend
	proxyHandler, err := proxy.NewHandler(route, deps.Logger)
	if err != nil {
		return err
	}

	routeLimiter := deps.RateLimiter
	if deps.Config.RateLimit.Enabled &&
		deps.RedisClient != nil &&
		route.RateLimit.RequestsPerSecond > 0 &&
		route.RateLimit.Burst > 0 {
		routeLimiter = ratelimiter.NewRedisTokenBucket(
			deps.RedisClient,
			route.RateLimit.RequestsPerSecond,
			route.RateLimit.Burst,
		)
	}

	authMw := middleware.NewAuthMiddleware(deps.JWTValidator, deps.Logger)
	middlewares := make([]func(http.Handler) http.Handler, 0, 2)
	if deps.Config.RateLimit.Enabled && routeLimiter != nil {
		rlMw := middleware.NewRateLimiterMiddleware(routeLimiter, deps.Logger)
		middlewares = append(middlewares, rlMw.Handler())
	}
	if route.AuthRequired {
		middlewares = append(middlewares, authMw.Handler())
	} else {
		middlewares = append(middlewares, authMw.OptionalAuth())
	}

	register := func(pattern string) {
		withRouteMiddleware := r.With(middlewares...)
		if len(route.Methods) > 0 {
			for _, method := range route.Methods {
				withRouteMiddleware.Method(method, pattern, proxyHandler)
			}
			return
		}

		withRouteMiddleware.Handle(pattern, proxyHandler)
	}

	register(route.Path)
	register(route.Path + "/*")

	deps.Logger.Info().
		Str("path", route.Path).
		Str("target", route.Target).
		Bool("auth_required", route.AuthRequired).
		Strs("methods", route.Methods).
		Msg("route registered")

	return nil
}

// healthHandler returns a simple health check response.
func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{
		"status": "healthy",
	})
}

// readyHandler returns a readiness check response.
func readyHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{
		"status": "ready",
	})
}
