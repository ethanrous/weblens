package cryptography_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJWTKeyFromEnv(t *testing.T) {
	expires := time.Now().Add(time.Hour)

	t.Run("uses env var when set", func(t *testing.T) {
		t.Setenv("WEBLENS_JWT_SECRET", "test-secret-key-that-is-long-enough-32chars!")
		cryptography.ReloadJWTKey()

		token, err := cryptography.GenerateJWT("session-id", expires)
		require.NoError(t, err)
		assert.NotEmpty(t, token)

		sessionID, err := cryptography.GetSessionIDFromToken(token)
		require.NoError(t, err)
		assert.Equal(t, "session-id", sessionID)
	})

	t.Run("generates random key when env var unset", func(t *testing.T) {
		t.Setenv("WEBLENS_JWT_SECRET", "")
		cryptography.ReloadJWTKey()

		token, err := cryptography.GenerateJWT("session-id", expires)
		require.NoError(t, err)

		sessionID, err := cryptography.GetSessionIDFromToken(token)
		require.NoError(t, err)
		assert.Equal(t, "session-id", sessionID)
	})

	t.Run("tokens from different keys are incompatible", func(t *testing.T) {
		t.Setenv("WEBLENS_JWT_SECRET", "key-one-aaaaaaaaaaaaaaaaaaaaaaaaa")
		cryptography.ReloadJWTKey()

		token1, err := cryptography.GenerateJWT("session-id", expires)
		require.NoError(t, err)

		t.Setenv("WEBLENS_JWT_SECRET", "key-two-bbbbbbbbbbbbbbbbbbbbbbbbb")
		cryptography.ReloadJWTKey()

		_, err = cryptography.GetSessionIDFromToken(token1)
		assert.Error(t, err, "token signed with different key should be rejected")
	})

	t.Run("rejects correctly signed tokens the server never issues", func(t *testing.T) {
		const secret = "test-secret-key-that-is-long-enough-32chars!"

		t.Setenv("WEBLENS_JWT_SECRET", secret)
		cryptography.ReloadJWTKey()

		expires := jwt.NewNumericDate(time.Now().Add(time.Hour))

		for name, token := range map[string]*jwt.Token{
			"other signing method": jwt.NewWithClaims(jwt.SigningMethodHS384, jwt.RegisteredClaims{ExpiresAt: expires}),
			"no expiry":            jwt.New(jwt.SigningMethodHS256),
		} {
			signed, err := token.SignedString([]byte(secret))
			require.NoError(t, err)

			_, err = cryptography.GetSessionIDFromToken(signed)
			assert.Error(t, err, name)
		}
	})
}

func TestValidateFilename(t *testing.T) {
	t.Run("rejects invalid filenames", func(t *testing.T) {
		invalidNames := []struct {
			name  string
			input string
		}{
			{"path traversal parent", ".."},
			{"path traversal with slash", "../etc/passwd"},
			{"forward slash", "foo/bar"},
			{"backslash", "foo\\bar"},
			{"dot current dir", "."},
			{"empty string", ""},
			{"exceeds max length", strings.Repeat("a", 256)},
		}

		for _, tt := range invalidNames {
			t.Run(tt.name, func(t *testing.T) {
				assert.Error(t, cryptography.ValidateFilename(tt.input))
			})
		}
	})

	t.Run("accepts valid filenames", func(t *testing.T) {
		validNames := []string{
			"photo.jpg",
			"my document.pdf",
			".hidden",
			"file-name_v2.tar.gz",
			"resume..v2.pdf",
			strings.Repeat("a", 255),
		}

		for _, name := range validNames {
			t.Run(name, func(t *testing.T) {
				assert.NoError(t, cryptography.ValidateFilename(name))
			})
		}
	})
}
