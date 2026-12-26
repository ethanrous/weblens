package auth_test

import (
	"context"
	"testing"

	"github.com/ethanrous/weblens/models/db"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/ethanrous/weblens/models/auth"
)

func TestGenerateNewToken(t *testing.T) {
	ctx := db.SetupTestDB(t, auth.TokenCollectionKey)

	t.Run("success", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		token, err := auth.GenerateNewToken(ctx, "nickname", "owner", "createdBy")

		assert.NoError(t, err)
		assert.NotNil(t, token)
		assert.Equal(t, "nickname", token.Nickname)
		assert.Equal(t, "owner", token.Owner)
	})
}

func TestGetTokensByUser(t *testing.T) {
	ctx := db.SetupTestDB(t, auth.TokenCollectionKey)

	t.Run("found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		_, err := auth.GenerateNewToken(ctx, "nickname", "owner", "towerID")
		assert.NoError(t, err)

		tokens, err := auth.GetTokensByUser(ctx, "owner")

		assert.NoError(t, err)
		assert.NotNil(t, tokens)
		assert.Len(t, tokens, 1)
	})

	t.Run("not found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		tokens, err := auth.GetTokensByUser(ctx, "nonexistent")

		assert.NoError(t, err)
		assert.Empty(t, tokens)
	})
}

func TestGetTokenByID(t *testing.T) {
	ctx := db.SetupTestDB(t, auth.TokenCollectionKey)

	t.Run("found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		created, err := auth.GenerateNewToken(ctx, "nickname", "owner", "towerID")
		assert.NoError(t, err)

		token, err := auth.GetTokenByID(ctx, created.ID)

		assert.NoError(t, err)
		assert.NotNil(t, token)
		assert.Equal(t, created.ID, token.ID)
	})

	t.Run("not found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		token, err := auth.GetTokenByID(ctx, primitive.NewObjectID())

		assert.Nil(t, token)
		assert.Equal(t, auth.ErrTokenNotFound, err)
	})
}

func TestGetToken(t *testing.T) {
	ctx := db.SetupTestDB(t, auth.TokenCollectionKey)

	t.Run("found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		created, err := auth.GenerateNewToken(ctx, "nickname", "owner", "towerID")
		assert.NoError(t, err)

		token, err := auth.GetToken(ctx, created.Token)

		assert.NoError(t, err)
		assert.Equal(t, created.ID, token.ID)
	})

	t.Run("not found", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		tokenBytes := [32]byte{}
		token, err := auth.GetToken(ctx, tokenBytes)

		assert.Error(t, err)
		assert.Equal(t, auth.Token{}, token)
	})
}

func TestDeleteToken(t *testing.T) {
	ctx := db.SetupTestDB(t, auth.TokenCollectionKey)

	t.Run("success", func(t *testing.T) {
		ctx = context.WithValue(ctx, "towerID", "towerID") //nolint:revive
		created, err := auth.GenerateNewToken(ctx, "nickname", "owner", "towerID")
		assert.NoError(t, err)

		err = auth.DeleteToken(ctx, created.ID)

		assert.NoError(t, err)

		// Verify deletion
		token, err := auth.GetTokenByID(ctx, created.ID)
		assert.Error(t, err)
		assert.Nil(t, token)
		assert.Equal(t, auth.ErrTokenNotFound, err)
	})
}
