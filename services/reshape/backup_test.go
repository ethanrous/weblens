package reshape_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// requireArrives sends a model as a backup does. A new field has to be set in the model, and then has to arrive.
func requireArrives[M, D any](t *testing.T, model M, toInfo func(context.Context, *M) D, toModel func(context.Context, D) (*M, error)) {
	t.Helper()

	for value, i := reflect.ValueOf(model), 0; i < value.NumField(); i++ {
		field := value.Type().Field(i)
		require.False(t, field.IsExported() && value.Field(i).IsZero(), field.Name)
	}

	bs, err := json.Marshal(toInfo(t.Context(), &model))
	require.NoError(t, err)

	var info D
	require.NoError(t, json.Unmarshal(bs, &info))

	received, err := toModel(t.Context(), info)
	require.NoError(t, err)
	assert.Equal(t, model, *received)
}

func TestBackupKeepsEveryField(t *testing.T) {
	requireArrives(t, usermodel.User{
		ID: primitive.NewObjectID(), Username: "username", DisplayName: "Full Name", Password: "hash", HomeID: "home", TrashID: "trash",
		CreatedBy: "tower", UserPerms: usermodel.UserPermissionOwner, Activated: true, UpdatedAt: 1,
	}, reshape.UserToUserInfoArchive, reshape.UserInfoArchiveToUser)

	requireArrives(t, auth.Token{
		ID: primitive.NewObjectID(), CreatedTime: time.UnixMilli(1), LastUsed: time.UnixMilli(2), Nickname: "nickname", Owner: "username",
		RemoteUsing: "remote", CreatedBy: "tower", Token: [32]byte{1, 0xff},
	}, reshape.TokenToTokenInfo, reshape.TokenInfoToToken)
}
