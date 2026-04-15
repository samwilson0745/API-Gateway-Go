package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testSecret = "test-secret-key-256-bits-long-xx"
	testIssuer = "test-issuer"
)

func TestValidate_ValidToken(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	tokenStr, err := GenerateToken(testSecret, testIssuer, "user-123", "test@example.com", "admin", time.Hour)
	require.NoError(t, err)

	claims, err := validator.Validate(tokenStr)
	require.NoError(t, err)

	assert.Equal(t, "user-123", claims.UserID)
	assert.Equal(t, "test@example.com", claims.Email)
	assert.Equal(t, "admin", claims.Role)
	assert.Equal(t, testIssuer, claims.Issuer)
}

func TestValidate_ExpiredToken(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	// Token that expired 1 hour ago
	tokenStr, err := GenerateToken(testSecret, testIssuer, "user-123", "test@example.com", "admin", -time.Hour)
	require.NoError(t, err)

	_, err = validator.Validate(tokenStr)
	assert.ErrorIs(t, err, ErrTokenExpired)
}

func TestValidate_InvalidSignature(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	// Sign with a different secret
	tokenStr, err := GenerateToken("wrong-secret-key-256-bits-long!", testIssuer, "user-123", "test@example.com", "admin", time.Hour)
	require.NoError(t, err)

	_, err = validator.Validate(tokenStr)
	assert.ErrorIs(t, err, ErrTokenInvalid)
}

func TestValidate_WrongIssuer(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	tokenStr, err := GenerateToken(testSecret, "wrong-issuer", "user-123", "test@example.com", "admin", time.Hour)
	require.NoError(t, err)

	_, err = validator.Validate(tokenStr)
	assert.ErrorIs(t, err, ErrTokenInvalid)
}

func TestValidate_EmptyToken(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	_, err := validator.Validate("")
	assert.ErrorIs(t, err, ErrTokenMissing)
}

func TestValidate_MalformedToken(t *testing.T) {
	validator := NewJWTValidator(testSecret, testIssuer)

	_, err := validator.Validate("not.a.valid.jwt.token")
	assert.ErrorIs(t, err, ErrTokenInvalid)
}
