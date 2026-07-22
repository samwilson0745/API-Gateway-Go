package config

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

var validMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodHead:    true,
	http.MethodPost:    true,
	http.MethodPut:     true,
	http.MethodPatch:   true,
	http.MethodDelete:  true,
	http.MethodConnect: true,
	http.MethodOptions: true,
	http.MethodTrace:   true,
}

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

// validate checks the config for mistakes that would otherwise fail silently
// or misroute traffic at request time — e.g. a typo'd HTTP method never
// matching, or a route with no target proxying nowhere. Failing fast at
// startup/reload is much easier to diagnose than a route that 404s forever.
func validate(cfg *GatewayConfig) error {
	seenPaths := make(map[string]bool, len(cfg.Routes))

	for i, route := range cfg.Routes {
		if route.Path == "" {
			return fmt.Errorf("route %d: path must not be empty", i)
		}
		if !strings.HasPrefix(route.Path, "/") {
			return fmt.Errorf("route %d (%s): path must start with /", i, route.Path)
		}
		if seenPaths[route.Path] {
			return fmt.Errorf("route %d (%s): duplicate path", i, route.Path)
		}
		seenPaths[route.Path] = true

		if route.Target == "" {
			return fmt.Errorf("route %d (%s): target must not be empty", i, route.Path)
		}
		target, err := url.Parse(route.Target)
		if err != nil || target.Scheme == "" || target.Host == "" {
			return fmt.Errorf("route %d (%s): target %q must be an absolute URL", i, route.Path, route.Target)
		}

		for _, method := range route.Methods {
			if !validMethods[strings.ToUpper(method)] {
				return fmt.Errorf("route %d (%s): invalid HTTP method %q", i, route.Path, method)
			}
		}
	}

	return nil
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

	if err := validate(cfg); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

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

		if err := validate(cfg); err != nil {
			// Invalid reload — keep serving the last known-good config
			fmt.Printf("config reload rejected: %v\n", err)
			return
		}

		m.mu.Lock()
		m.config = cfg
		m.mu.Unlock()

		if onChange != nil {
			onChange(cfg)
		}
	})
	m.v.WatchConfig()
}
