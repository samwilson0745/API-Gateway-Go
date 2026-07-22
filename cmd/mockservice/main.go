package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

// mockService is a simple HTTP server that echoes request details.
// It's used for development and testing of the API gateway.
func main() {
	port := flag.Int("port", 8081, "port to listen on")
	name := flag.String("name", "", "service name (defaults to service-{port})")
	flag.Parse()

	if *name == "" {
		*name = fmt.Sprintf("service-%d", *port)
	}

	mux := http.NewServeMux()

	// Echo handler — returns request details as JSON
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		response := map[string]interface{}{
			"service":     *name,
			"method":      r.Method,
			"path":        r.URL.Path,
			"query":       r.URL.RawQuery,
			"timestamp":   time.Now().UTC().Format(time.RFC3339),
			"headers":     flattenHeaders(r.Header),
			"remote_addr": r.RemoteAddr,
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(response)
	})

	// Health check
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"status":  "healthy",
			"service": *name,
		})
	})

	// Simulate slow responses for timeout testing
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"status":  "ok",
			"message": "slow response completed",
		})
	})

	// Simulate errors for circuit breaker testing
	mux.HandleFunc("/error", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{
			"error":   "internal error",
			"message": "simulated backend failure",
		})
	})

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("🔧 Mock %s listening on %s", *name, addr)
	log.Printf("  Endpoints:")
	log.Printf("    GET /         — Echo request details")
	log.Printf("    GET /health   — Health check")
	log.Printf("    GET /slow     — Simulated slow response (5s)")
	log.Printf("    GET /error    — Simulated 500 error")

	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}

// flattenHeaders converts http.Header to a simple map[string]string.
func flattenHeaders(h http.Header) map[string]string {
	result := make(map[string]string, len(h))
	for key, values := range h {
		if len(values) > 0 {
			result[key] = values[0]
		}
	}
	return result
}
