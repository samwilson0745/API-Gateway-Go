.PHONY: build run test lint clean docker-up docker-down fmt token

GO := /usr/local/go/bin/go
BINARY := bin/gateway
CONFIG := configs/gateway.yaml

## build: Build the gateway binary
build:
	$(GO) build -o $(BINARY) ./cmd/gateway

## run: Build and run the gateway
run: build
	./$(BINARY) -config $(CONFIG)

## test: Run all tests with race detection and coverage
test:
	$(GO) test ./... -v -race -cover -count=1

## test-short: Run tests without integration tests
test-short:
	$(GO) test ./... -v -short -race -cover

## lint: Run go vet
lint:
	$(GO) vet ./...

## fmt: Format all Go files
fmt:
	$(GO) fmt ./...

## clean: Remove build artifacts
clean:
	rm -rf bin/

## docker-up: Start Docker services (Redis + mock backends)
docker-up:
	docker-compose up -d

## docker-down: Stop Docker services
docker-down:
	docker-compose down

## token: Generate a test JWT signed with the configured secret/issuer
token:
	$(GO) run ./cmd/tokengen -config $(CONFIG) -header

## mock: Run the mock backend service
mock:
	$(GO) run ./cmd/mockservice -port 8081 &
	$(GO) run ./cmd/mockservice -port 8082 &
	$(GO) run ./cmd/mockservice -port 8083 &

## help: Show this help
help:
	@echo "Available targets:"
	@grep -E '^## ' Makefile | sed 's/## /  /'
