package reshape

import (
	"context"
	"encoding/base64"

	auth_model "github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/modules/wlstructs"
)

// TokenToTokenInfo converts an auth Token to a TokenInfo structure suitable for API responses.
func TokenToTokenInfo(_ context.Context, t *auth_model.Token) wlstructs.TokenInfo {
	tokenStr := base64.StdEncoding.EncodeToString(t.Token[:])

	return wlstructs.TokenInfo{
		ID:          t.ID.Hex(),
		CreatedTime: t.CreatedTime.UnixMilli(),
		LastUsed:    t.LastUsed.UnixMilli(),
		Nickname:    t.Nickname,
		Owner:       t.Owner,
		RemoteUsing: t.RemoteUsing,
		CreatedBy:   t.CreatedBy,
		Token:       tokenStr,
	}
}

// TokensToTokenInfos converts a slice of auth Tokens to a slice of TokenInfo structures suitable for API responses.
func TokensToTokenInfos(ctx context.Context, tokens []*auth_model.Token) []wlstructs.TokenInfo {
	tokenInfos := make([]wlstructs.TokenInfo, len(tokens))
	for i, t := range tokens {
		tokenInfos[i] = TokenToTokenInfo(ctx, t)
	}

	return tokenInfos
}
