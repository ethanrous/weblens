package cryptography_test

import (
	"context"
	"testing"
	"time"

	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestRandomInt(t *testing.T) {
	t.Run("generates random int within limit", func(t *testing.T) {
		for range 100 {
			result, err := cryptography.RandomInt(10)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, result, int64(0))
			assert.Less(t, result, int64(10))
		}
	})

	t.Run("generates random int with large limit", func(t *testing.T) {
		result, err := cryptography.RandomInt(1000000)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, result, int64(0))
		assert.Less(t, result, int64(1000000))
	})

	t.Run("generates different values", func(t *testing.T) {
		seen := make(map[int64]bool)

		for range 100 {
			result, err := cryptography.RandomInt(1000)
			require.NoError(t, err)

			seen[result] = true
		}
		// Should have generated multiple different values
		assert.Greater(t, len(seen), 1)
	})
}

func TestRandomString(t *testing.T) {
	t.Run("generates string of correct length", func(t *testing.T) {
		result, err := cryptography.RandomString(10)
		require.NoError(t, err)
		assert.Equal(t, 10, len(result))
	})

	t.Run("generates string with only alphanumeric chars", func(t *testing.T) {
		result, err := cryptography.RandomString(100)
		require.NoError(t, err)

		for _, c := range result {
			isLower := c >= 'a' && c <= 'z'
			isUpper := c >= 'A' && c <= 'Z'
			isDigit := c >= '0' && c <= '9'
			assert.True(t, isLower || isUpper || isDigit, "unexpected char: %c", c)
		}
	})

	t.Run("generates zero length string", func(t *testing.T) {
		result, err := cryptography.RandomString(0)
		require.NoError(t, err)
		assert.Equal(t, "", result)
	})

	t.Run("generates different strings", func(t *testing.T) {
		s1, err := cryptography.RandomString(32)
		require.NoError(t, err)
		s2, err := cryptography.RandomString(32)
		require.NoError(t, err)
		assert.NotEqual(t, s1, s2)
	})
}

func TestRandomBytes(t *testing.T) {
	t.Run("generates bytes of correct length", func(t *testing.T) {
		result, err := cryptography.RandomBytes(16)
		require.NoError(t, err)
		assert.Equal(t, 16, len(result))
	})

	t.Run("generates zero length bytes", func(t *testing.T) {
		result, err := cryptography.RandomBytes(0)
		require.NoError(t, err)
		assert.Equal(t, 0, len(result))
	})

	t.Run("generates different byte sequences", func(t *testing.T) {
		b1, err := cryptography.RandomBytes(32)
		require.NoError(t, err)
		b2, err := cryptography.RandomBytes(32)
		require.NoError(t, err)
		assert.NotEqual(t, b1, b2)
	})
}

func TestHashString(t *testing.T) {
	t.Run("hashes string to base64", func(t *testing.T) {
		result := cryptography.HashString("hello")
		assert.NotEmpty(t, result)
		// SHA-256 produces 32 bytes, base64 encodes to ~43 chars
		assert.Greater(t, len(result), 40)
	})

	t.Run("same input produces same hash", func(t *testing.T) {
		h1 := cryptography.HashString("test")
		h2 := cryptography.HashString("test")
		assert.Equal(t, h1, h2)
	})

	t.Run("different inputs produce different hashes", func(t *testing.T) {
		h1 := cryptography.HashString("test1")
		h2 := cryptography.HashString("test2")
		assert.NotEqual(t, h1, h2)
	})

	t.Run("empty string can be hashed", func(t *testing.T) {
		result := cryptography.HashString("")
		assert.NotEmpty(t, result)
	})
}

func TestHashUserPassword(t *testing.T) {
	// Use minimal bcrypt cost for faster tests
	ctx := context.WithValue(context.Background(), cryptography.BcryptDifficultyCtxKey, bcrypt.MinCost)

	t.Run("hashes password", func(t *testing.T) {
		hash, err := cryptography.HashUserPassword(ctx, "password123")
		require.NoError(t, err)
		assert.NotEmpty(t, hash)
		assert.NotEqual(t, "password123", hash)
	})

	t.Run("same password produces different hashes", func(t *testing.T) {
		h1, err := cryptography.HashUserPassword(ctx, "password")
		require.NoError(t, err)
		h2, err := cryptography.HashUserPassword(ctx, "password")
		require.NoError(t, err)
		// bcrypt uses random salt, so hashes should differ
		assert.NotEqual(t, h1, h2)
	})
}

func TestVerifyUserPassword(t *testing.T) {
	// Use minimal bcrypt cost for faster tests
	ctx := context.WithValue(context.Background(), cryptography.BcryptDifficultyCtxKey, bcrypt.MinCost)

	t.Run("verifies correct password", func(t *testing.T) {
		password := "correctPassword123"
		hash, err := cryptography.HashUserPassword(ctx, password)
		require.NoError(t, err)

		err = cryptography.VerifyUserPassword(password, hash)
		assert.NoError(t, err)
	})

	t.Run("rejects wrong password", func(t *testing.T) {
		password := "correctPassword"
		hash, err := cryptography.HashUserPassword(ctx, password)
		require.NoError(t, err)

		err = cryptography.VerifyUserPassword("wrongPassword", hash)
		assert.Error(t, err)
	})
}

func TestGetSessionIDFromToken(t *testing.T) {
	expired, err := cryptography.GenerateJWT("session-id", time.Now().Add(-time.Hour))
	require.NoError(t, err)

	for name, token := range map[string]string{
		"empty":     "",
		"malformed": "invalid.token.here",
		"expired":   expired,
	} {
		t.Run("returns error for "+name+" token", func(t *testing.T) {
			_, err := cryptography.GetSessionIDFromToken(token)
			assert.Error(t, err)
		})
	}
}
