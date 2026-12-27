package wlstructs

// TokenInfo represents an authentication token with metadata about its creation and usage.
type TokenInfo struct {
	ID          string `json:"id" validate:"required"`
	CreatedTime int64  `json:"createdTime" validate:"required" format:"int64"`
	LastUsed    int64  `json:"lastUsed" validate:"required" format:"int64"`
	Nickname    string `json:"nickname" validate:"required"`
	Owner       string `json:"owner" validate:"required"`
	Token       string `json:"token" validate:"required"`
} //	@name	TokenInfo
