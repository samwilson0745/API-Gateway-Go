package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
	"github.com/sohamdebmajumder/api-gateway/internal/config"
	"github.com/sohamdebmajumder/api-gateway/internal/ratelimiter"
	"github.com/sohamdebmajumder/api-gateway/internal/router"
	pkglogger "github.com/sohamdebmajumder/api-gateway/pkg/logger"
)

func main() {
	// Parse flags
	configPath := flag.String("config", "configs/gateway.yaml", "path to the gateway configuration file")
	flag.Parse()

	// ─── Configuration ────────────────────────────────────────────────────
	cfgManager, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		os.Exit(1)
	}
	cfg := cfgManager.Get()

	// ─── Logger ───────────────────────────────────────────────────────────
	log := pkglogger.New(cfg.Logging.Level)
	log.Info().
		Str("config", *configPath).
		Int("port", cfg.Server.Port).
		Int("routes", len(cfg.Routes)).
		Msg("starting API gateway")

	// ─── Redis Client ─────────────────────────────────────────────────────
	var redisClient *redis.Client
	if cfg.RateLimit.Enabled {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})

		// Test Redis connection
		ctx := context.Background()
		if err := redisClient.Ping(ctx).Err(); err != nil {
			log.Warn().
				Err(err).
				Str("addr", cfg.Redis.Addr).
				Msg("redis connection failed, rate limiting will be unavailable")
		} else {
			log.Info().
				Str("addr", cfg.Redis.Addr).
				Msg("connected to redis")
		}

		defer redisClient.Close()
	}

	// ─── JWT Validator ────────────────────────────────────────────────────
	jwtValidator := auth.NewJWTValidator(cfg.Auth.JWTSecret, cfg.Auth.JWTIssuer)
	rateLimiterInstance := buildRateLimiter(cfg, redisClient)

	// ─── Router ───────────────────────────────────────────────────────────
	r, err := buildRouter(log, cfg, jwtValidator, rateLimiterInstance, redisClient)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize router")
	}
	handler := newReloadableHandler(r)

	// ─── HTTP Server ──────────────────────────────────────────────────────
	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:      handler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	// ─── Config Hot-Reload ────────────────────────────────────────────────
	cfgManager.WatchChanges(func(newCfg *config.GatewayConfig) {
		nextValidator := jwtValidator
		nextRateLimiter := buildRateLimiter(newCfg, redisClient)
		if newCfg.Auth.JWTSecret != cfg.Auth.JWTSecret || newCfg.Auth.JWTIssuer != cfg.Auth.JWTIssuer {
			nextValidator = auth.NewJWTValidator(newCfg.Auth.JWTSecret, newCfg.Auth.JWTIssuer)
		}

		nextRouter, err := buildRouter(log, newCfg, nextValidator, nextRateLimiter, redisClient)
		if err != nil {
			log.Error().Err(err).Msg("configuration reload failed; keeping previous router")
			return
		}

		handler.Update(nextRouter)
		jwtValidator = nextValidator
		rateLimiterInstance = nextRateLimiter
		cfg = newCfg

		log.Info().
			Int("routes", len(newCfg.Routes)).
			Msg("configuration reloaded")
	})

	// ─── Graceful Shutdown ────────────────────────────────────────────────
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	// Start server in a goroutine
	go func() {
		log.Info().
			Str("addr", srv.Addr).
			Msg("HTTP server listening")

		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("server error")
		}
	}()

	// Block until shutdown signal
	sig := <-shutdown
	log.Info().
		Str("signal", sig.String()).
		Msg("shutting down gracefully")

	// Create shutdown context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Error().Err(err).Msg("server shutdown error")
		os.Exit(1)
	}

	log.Info().Msg("server stopped")
}

func buildRouter(
	logger zerolog.Logger,
	cfg *config.GatewayConfig,
	jwtValidator *auth.JWTValidator,
	rateLimiter ratelimiter.RateLimiter,
	redisClient *redis.Client,
) (http.Handler, error) {
	deps := router.Dependencies{
		Logger:       logger,
		JWTValidator: jwtValidator,
		RateLimiter:  rateLimiter,
		RedisClient:  redisClient,
		Config:       cfg,
	}

	return router.New(deps)
}

func buildRateLimiter(cfg *config.GatewayConfig, redisClient *redis.Client) ratelimiter.RateLimiter {
	if !cfg.RateLimit.Enabled || redisClient == nil {
		return nil
	}

	if cfg.RateLimit.RequestsPerSecond <= 0 || cfg.RateLimit.Burst <= 0 {
		return nil
	}

	return ratelimiter.NewRedisTokenBucket(
		redisClient,
		cfg.RateLimit.RequestsPerSecond,
		cfg.RateLimit.Burst,
	)
}

// printBanner prints a startup banner to the log.
func printBanner(log zerolog.Logger) {
	log.Info().Msg(`
    ╔═══════════════════════════════════╗
    ║       🚀 API Gateway v1.0        ║
    ╚═══════════════════════════════════╝`)
}
