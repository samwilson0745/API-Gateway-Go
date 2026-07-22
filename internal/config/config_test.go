package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidate_RejectsEmptyTarget(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "/api/users", Target: ""},
		},
	}

	err := validate(cfg)
	assert.ErrorContains(t, err, "target must not be empty")
}

func TestValidate_RejectsRelativeTarget(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "/api/users", Target: "localhost:8081"},
		},
	}

	err := validate(cfg)
	assert.ErrorContains(t, err, "absolute URL")
}

func TestValidate_RejectsPathWithoutLeadingSlash(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "api/users", Target: "http://localhost:8081"},
		},
	}

	err := validate(cfg)
	assert.ErrorContains(t, err, "must start with /")
}

func TestValidate_RejectsDuplicatePaths(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "/api/users", Target: "http://localhost:8081"},
			{Path: "/api/users", Target: "http://localhost:8082"},
		},
	}

	err := validate(cfg)
	assert.ErrorContains(t, err, "duplicate path")
}

func TestValidate_RejectsInvalidMethod(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "/api/users", Target: "http://localhost:8081", Methods: []string{"FETCH"}},
		},
	}

	err := validate(cfg)
	assert.ErrorContains(t, err, "invalid HTTP method")
}

func TestValidate_AcceptsWellFormedRoutes(t *testing.T) {
	cfg := &GatewayConfig{
		Routes: []RouteConfig{
			{Path: "/api/users", Target: "http://localhost:8081", Methods: []string{"GET", "post"}},
			{Path: "/api/products", Target: "http://localhost:8082"},
		},
	}

	assert.NoError(t, validate(cfg))
}
