package wlstructs

// TowerInfo represents information about a server instance in the Weblens cluster.
type TowerInfo struct {
	ID   string `json:"id" validate:"required"`
	Name string `json:"name" validate:"required"`

	// core for an initialized server. For a remote, core means that this server backs it up, and backup that it backs up this server
	Role string `json:"role" validate:"required"`

	// Address of a remote that this server backs up
	Address string `json:"coreAddress" validate:"required"`

	// Role the server is currently reporting. This is used to determine if the server is online (and functional) or not
	ReportedRole string `json:"reportedRole" validate:"required"`

	LastBackup int64 `json:"lastBackup" validate:"required" format:"int64"`

	BackupSize int64 `json:"backupSize" validate:"required" format:"int64"`

	UserCount int `json:"userCount" validate:"required"`

	Online bool `json:"online" validate:"required"`

	Started bool `json:"started" validate:"required"`

	LogLevel string `json:"logLevel,omitempty"`

	// BuildVersion is the build version of the running server binary, sourced
	// from WEBLENS_BUILD_VERSION or the embedded VCS revision.
	BuildVersion string `json:"buildVersion,omitempty"`

	// EmbedAvailable reports whether the embedding service is reachable; only populated for the local server.
	EmbedAvailable bool `json:"embedAvailable"`
} //	@name	TowerInfo

// TowerHealth represents the health status of the server instance.
type TowerHealth struct {
	Status string `json:"status" validate:"required" enums:"healthy,unhealthy"`
} //	@name	TowerHealth
