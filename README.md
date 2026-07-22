# API Gateway

A lightweight Go API gateway that provides:

- Config-driven path and method routing
- Reverse proxying to backend services
- JWT authentication
- Redis-backed rate limiting
- Structured logging and Prometheus metrics
- Circuit breaker support
- Config hot reload

## Project Layout

- `cmd/gateway`: main gateway service
- `cmd/mockservice`: simple backend used for local development
- `configs/gateway.yaml`: gateway routes and runtime configuration
- `internal/...`: auth, router, middleware, proxy, config, and rate limiter packages

## Prerequisites

- Go `1.23+`
- Docker and Docker Compose if you want to run Redis and mock backends in containers
- Redis if you want rate limiting enabled outside Docker

## Start The Service

### Option 1: Run everything with Docker

From the project root:

```bash
docker-compose up --build
```

This starts:

- Redis on `localhost:6379`
- Mock user service on `localhost:8081`
- Mock product service on `localhost:8082`
- Mock order service on `localhost:8083`
- API gateway on `localhost:8080`

Useful commands:

```bash
docker-compose up -d --build
docker-compose logs -f gateway
docker-compose down
```

### Option 2: Run locally with Go

1. Start Redis.

With Docker:

```bash
docker-compose up -d redis
```

2. Start the mock backend services in separate terminals:

```bash
go run ./cmd/mockservice -port 8081 -name user-service
go run ./cmd/mockservice -port 8082 -name product-service
go run ./cmd/mockservice -port 8083 -name order-service
```

3. Start the gateway:

```bash
go run ./cmd/gateway -config configs/gateway.yaml
```

You can also use the Makefile:

```bash
make build
make run
```

## Default Endpoints

- `GET /health`: gateway health check
- `GET /ready`: gateway readiness check; returns `503` if rate limiting is enabled and Redis is unreachable
- `GET /metrics`: Prometheus metrics, including per-route circuit breaker state (`gateway_circuit_breaker_state`)

Configured routes in `configs/gateway.yaml`:

- `/api/users` -> `http://localhost:8081` and requires JWT auth
- `/api/products` -> `http://localhost:8082`
- `/api/orders` -> `http://localhost:8083` and requires JWT auth

## Quick Manual Checks

Health check:

```bash
curl http://localhost:8080/health
```

Public route:

```bash
curl "http://localhost:8080/api/products?limit=5"
```

Protected route without a token:

```bash
curl http://localhost:8080/api/users
```

That should return `401 Unauthorized`.

Protected route with a generated token:

```bash
make token
# copy the printed "Authorization: Bearer <token>" line into your next request
curl http://localhost:8080/api/users -H "Authorization: Bearer <token>"
```

## JWT Notes

The default config uses:

- issuer: `api-gateway`
- secret: `super-secret-key-change-me-in-production-256bit`

Protected routes require a valid Bearer token signed with that secret and issuer.

Use `cmd/tokengen` to mint a test token without hand-writing one. It reads the
secret/issuer from `configs/gateway.yaml` by default, so a generated token
always matches whatever the gateway is actually configured with:

```bash
go run ./cmd/tokengen -user-id alice -role admin -ttl 30m
# or: make token
```

For real deployments, replace the default secret in `configs/gateway.yaml` or inject it from environment/config management.

## Configuration

The gateway reads `configs/gateway.yaml`. It defines:

- server timeouts and port
- Redis connection settings
- JWT settings
- global rate limiting
- per-route targets, auth requirements, methods, route-specific rate limits, and circuit breaker settings

The service watches the config file and reloads route/auth/rate-limit behavior when the file changes.

## Testing

### Run the full test suite

```bash
go test ./...
```

Or with the Makefile:

```bash
make test
```

`make test` runs with `-race` and coverage enabled, so it is slower but better for CI-style verification.

### Run a faster local pass

```bash
go test ./cmd/gateway ./internal/auth ./internal/config ./internal/middleware ./internal/proxy ./internal/ratelimiter ./internal/router
```

### Important note about local test execution

Some tests use loopback listeners via `httptest` and `miniredis`. Run tests in a normal local shell, not in a restricted sandbox that blocks opening local ports.

## Development Helpers

Format code:

```bash
make fmt
```

Run vet:

```bash
make lint
```

Start local dependencies:

```bash
make docker-up
```

Stop local dependencies:

```bash
make docker-down
```
