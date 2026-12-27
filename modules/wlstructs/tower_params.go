package wlstructs

// InitServerParams contains parameters for initializing a server.
type InitServerParams struct {
	Name string `json:"name" validate:"required"`

	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
	FullName string `json:"fullName"`
}

// NewServerParams contains parameters for creating a new server.
type NewServerParams struct {
	ID          string `json:"serverID"`
	Role        string `json:"role"`
	Name        string `json:"name"`
	CoreAddress string `json:"coreAddress"`
	UsingKey    string `json:"usingKey"`
} //	@name	NewServerParams

// SetConfigParam represents a single configuration key-value pair.
type SetConfigParam struct {
	ConfigKey   string `json:"configKey"`
	ConfigValue any    `json:"configValue"`
}

// FeatureFlagParams represents a list of configuration parameters to set.
type FeatureFlagParams []SetConfigParam //	@name	FeatureFlagParams
