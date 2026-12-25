package featureflags_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/featureflags"
	"github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSaveFlagsRolledBack(t *testing.T) {
	ctx := db.SetupTestDBWithCache(t, featureflags.FeatureFlagCollectionKey)

	errRollback := errors.New("roll back")
	err := db.WithTransaction(ctx, func(txCtx context.Context) error {
		flags := featureflags.Default()
		flags.AllowRegistrations = !flags.AllowRegistrations

		require.NoError(t, featureflags.SaveFlags(wlcontext.ToZ(ctx).WithContext(txCtx), flags))

		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	flags, err := featureflags.GetFlags(ctx)
	require.NoError(t, err)
	assert.Equal(t, featureflags.Default(), flags)
}
