package config

import (
	"fmt"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

// GatewayConfig holds the entire gateway configuration.
type GatewayConfig struct {
	Server    ServerConfig    `mapstructure:"server"`
	Redis     RedisConfig     `mapstructure:"redis"`
	Auth      AuthConfig      `mapstructure:"auth"`
	RateLimit RateLimitConfig `mapstructure:"rate_limit"`
	Logging   LoggingConfig   `mapstructure:"logging"`
	Routes    []RouteConfig   `mapstructure:"routes"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port            int           `mapstructure:"port"`
	ReadTimeout     time.Duration `mapstructure:"read_timeout"`
	WriteTimeout    time.Duration `mapstructure:"write_timeout"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
}

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	Addr     string `mapstructure:"addr"`
	Password string `mapstructure:"password"`
	DB       int    `mapstructure:"db"`
}

// AuthConfig holds JWT authentication settings.
type AuthConfig struct {
	JWTSecret string `mapstructure:"jwt_secret"`
	JWTIssuer string `mapstructure:"jwt_issuer"`
}

// RateLimitConfig holds global rate limiting settings.
type RateLimitConfig struct {
	Enabled           bool    `mapstructure:"enabled"`
	RequestsPerSecond float64 `mapstructure:"requests_per_second"`
	Burst             int     `mapstructure:"burst"`
}

// RouteRateLimitConfig holds per-route rate limiting overrides.
type RouteRateLimitConfig struct {
	RequestsPerSecond float64 `mapstructure:"requests_per_second"`
	Burst             int     `mapstructure:"burst"`
}

// CircuitBreakerConfig holds circuit breaker settings per route.
type CircuitBreakerConfig struct {
	MaxRequests uint32        `mapstructure:"max_requests"`
	Interval    time.Duration `mapstructure:"interval"`
	Timeout     time.Duration `mapstructure:"timeout"`
}

// RouteConfig defines a single route mapping.
type RouteConfig struct {
	Path           string               `mapstructure:"path"`
	Target         string               `mapstructure:"target"`
	StripPrefix    bool                 `mapstructure:"strip_prefix"`
	AuthRequired   bool                 `mapstructure:"auth_required"`
	Methods        []string             `mapstructure:"methods"`
	RateLimit      RouteRateLimitConfig `mapstructure:"rate_limit"`
	CircuitBreaker CircuitBreakerConfig `mapstructure:"circuit_breaker"`
}

// LoggingConfig holds logging settings.
type LoggingConfig struct {
	Level string `mapstructure:"level"`
}

// Manager provides thread-safe access to configuration with hot-reload support.
type Manager struct {
	mu     sync.RWMutex
	config *GatewayConfig
	v      *viper.Viper
}

func applyDefaults(cfg *GatewayConfig) {
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 8080
	}
	if cfg.Server.ReadTimeout == 0 {
		cfg.Server.ReadTimeout = 15 * time.Second
	}
	if cfg.Server.WriteTimeout == 0 {
		cfg.Server.WriteTimeout = 15 * time.Second
	}
	if cfg.Server.ShutdownTimeout == 0 {
		cfg.Server.ShutdownTimeout = 10 * time.Second
	}
	if cfg.Logging.Level == "" {
		cfg.Logging.Level = "info"
	}
}

// Load reads the configuration from the given file path and returns a Manager.
func Load(path string) (*Manager, error) {
	v := viper.New()
	v.SetConfigFile(path)

	// Environment variable overrides (e.g., GATEWAY_SERVER_PORT)
	v.SetEnvPrefix("GATEWAY")
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	cfg := &GatewayConfig{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	applyDefaults(cfg)

	return &Manager{
		config: cfg,
		v:      v,
	}, nil
}

// Get returns a snapshot of the current configuration.
func (m *Manager) Get() *GatewayConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// WatchChanges starts watching the config file for changes and invokes
// the callback whenever the config is successfully reloaded.
func (m *Manager) WatchChanges(onChange func(cfg *GatewayConfig)) {
	m.v.OnConfigChange(func(e fsnotify.Event) {
		cfg := &GatewayConfig{}
		if err := m.v.Unmarshal(cfg); err != nil {
			// Log error but don't crash — keep old config
			fmt.Printf("config reload error: %v\n", err)
			return
		}
		applyDefaults(cfg)

		m.mu.Lock()
		m.config = cfg
		m.mu.Unlock()

		if onChange != nil {
			onChange(cfg)
		}
	})
	m.v.WatchConfig()
}
