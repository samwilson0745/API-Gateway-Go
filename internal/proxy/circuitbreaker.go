package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog"
	"github.com/sony/gobreaker"

	"github.com/sohamdebmajumder/api-gateway/internal/config"
	"github.com/sohamdebmajumder/api-gateway/internal/middleware"
)

var (
	cbStateGaugeOnce sync.Once
	cbStateGauge     *prometheus.GaugeVec
)

// circuitBreakerStateGauge returns the shared, lazily-registered gauge that
// exposes each route's circuit breaker state via /metrics. It's a singleton
// (like middleware.Metrics) because config hot-reload rebuilds the router —
// and every route's circuit breaker with it — so a plain promauto call here
// would try to register the same collector name twice and panic.
func circuitBreakerStateGauge() *prometheus.GaugeVec {
	cbStateGaugeOnce.Do(func() {
		cbStateGauge = promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "gateway_circuit_breaker_state",
				Help: "Circuit breaker state per route: 0=closed, 1=half-open, 2=open.",
			},
			[]string{"route"},
		)
	})
	return cbStateGauge
}

func stateValue(s gobreaker.State) float64 {
	switch s {
	case gobreaker.StateClosed:
		return 0
	case gobreaker.StateHalfOpen:
		return 1
	case gobreaker.StateOpen:
		return 2
	default:
		return -1
	}
}

// CircuitBreaker wraps sony/gobreaker to provide circuit breaker functionality
// per backend service, preventing cascading failures.
//
// States:
//   - Closed: requests flow normally; failures are counted
//   - Open: requests are immediately rejected; service is considered unhealthy
//   - Half-Open: a limited number of probe requests are allowed to test recovery
type CircuitBreaker struct {
	breaker *gobreaker.CircuitBreaker
	log     zerolog.Logger
}

// NewCircuitBreaker creates a new circuit breaker for a route with the given configuration.
func NewCircuitBreaker(name string, cfg config.CircuitBreakerConfig, log zerolog.Logger) *CircuitBreaker {
	cbLog := log.With().Str("circuit_breaker", name).Logger()

	settings := gobreaker.Settings{
		Name:        name,
		MaxRequests: cfg.MaxRequests, // max requests in half-open state
		Interval:    cfg.Interval,    // cycle period for closed state counters
		Timeout:     cfg.Timeout,     // duration in open state before switching to half-open

		// ReadyToTrip determines when to trip the circuit breaker.
		// Trip when >50% of requests fail and at least 5 requests have been made.
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			failureRatio := float64(counts.TotalFailures) / float64(counts.Requests)
			return counts.Requests >= 5 && failureRatio >= 0.5
		},

		OnStateChange: func(name string, from gobreaker.State, to gobreaker.State) {
			cbLog.Warn().
				Str("from", from.String()).
				Str("to", to.String()).
				Msg("circuit breaker state changed")

			circuitBreakerStateGauge().WithLabelValues(name).Set(stateValue(to))
		},
	}

	circuitBreakerStateGauge().WithLabelValues(name).Set(stateValue(gobreaker.StateClosed))

	return &CircuitBreaker{
		breaker: gobreaker.NewCircuitBreaker(settings),
		log:     cbLog,
	}
}

// Execute runs the handler through the circuit breaker.
// If the circuit is open, it returns 503 Service Unavailable immediately.
func (cb *CircuitBreaker) Execute(w http.ResponseWriter, r *http.Request, handler func(http.ResponseWriter, *http.Request)) {
	// Wrap the handler execution for the circuit breaker
	_, err := cb.breaker.Execute(func() (interface{}, error) {
		// Use a probe writer to determine success/failure
		probe := &circuitBreakerProbe{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		handler(probe, r)

		// Treat 5xx responses as failures for the circuit breaker
		if probe.statusCode >= 500 {
			return nil, fmt.Errorf("upstream returned %d", probe.statusCode)
		}

		return nil, nil
	})

	if err != nil {
		// Check if the error is from the circuit breaker itself (circuit open)
		if err == gobreaker.ErrOpenState || err == gobreaker.ErrTooManyRequests {
			requestID := middleware.GetRequestID(r.Context())
			cb.log.Warn().
				Str("request_id", requestID).
				Str("state", cb.breaker.State().String()).
				Str("path", r.URL.Path).
				Msg("circuit breaker rejected request")

			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", fmt.Sprintf("%d", int(30*time.Second/time.Second)))
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{
				"error":      "service unavailable",
				"message":    "the upstream service is currently unavailable, please try again later",
				"request_id": requestID,
			})
		}
		// For upstream errors (5xx), the response was already written by the probe
	}
}

// State returns the current circuit breaker state as a string.
func (cb *CircuitBreaker) State() string {
	return cb.breaker.State().String()
}

// circuitBreakerProbe wraps ResponseWriter to capture the status code
// for circuit breaker failure detection.
type circuitBreakerProbe struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
}

func (p *circuitBreakerProbe) WriteHeader(code int) {
	if !p.wroteHeader {
		p.statusCode = code
		p.wroteHeader = true
		p.ResponseWriter.WriteHeader(code)
	}
}

func (p *circuitBreakerProbe) Write(b []byte) (int, error) {
	if !p.wroteHeader {
		p.wroteHeader = true
	}
	return p.ResponseWriter.Write(b)
}

// Flush implements http.Flusher for streaming responses.
func (p *circuitBreakerProbe) Flush() {
	if f, ok := p.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
