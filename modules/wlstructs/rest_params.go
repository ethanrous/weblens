package wlstructs

// UpdateFileParams represents parameters for updating a file's name.
type UpdateFileParams struct {
	NewName string `json:"newName"`
} //	@name	UpdateFileParams

// MoveFilesParams represents parameters for moving multiple files to a new parent folder.
type MoveFilesParams struct {
	NewParentID string   `json:"newParentID"`
	Files       []string `json:"fileIDs"`
} //	@name	MoveFilesParams

// FilesListParams represents a list of file IDs for batch operations.
type FilesListParams struct {
	FileIDs []string `json:"fileIDs"`
} //	@name	FilesListParams

// MediaIDsParams represents a list of media IDs for batch operations.
type MediaIDsParams struct {
	MediaIDs []string `json:"mediaIDs"`
} //	@name	MediaIDsParams

// NewFileParams represents parameters for creating a new file or folder.
type NewFileParams struct {
	ParentFolderID string `json:"parentFolderID"`
	NewFileName    string `json:"newFileName"`
	FileSize       int64  `json:"fileSize" format:"int64"`
	IsDir          bool   `json:"isDir"`
} //	@name	NewFileParams

// NewFilesParams represents parameters for creating multiple files or folders.
type NewFilesParams struct {
	NewFiles []NewFileParams `json:"newFiles"`
} //	@name	NewFilesParams

// NewUploadParams represents parameters for initiating a file upload.
type NewUploadParams struct {
	RootFolderID string `json:"rootFolderID"`
	ChunkSize    int64  `json:"chunkSize" format:"int64"`
} //	@name	NewUploadParams

// PasswordUpdateParams represents parameters for updating a user's password.
type PasswordUpdateParams struct {
	OldPass string `json:"oldPassword"`
	NewPass string `json:"newPassword" validate:"required"`
} //	@name	PasswordUpdateParams

// FileShareParams represents parameters for creating a file share.
type FileShareParams struct {
	FileID       string   `json:"fileID"`
	Users        []string `json:"users"`
	Public       bool     `json:"public"`
	Wormhole     bool     `json:"wormhole"`
	TimelineOnly bool     `json:"timelineOnly"`
} //	@name	FileShareParams

// CreateFolderBody represents parameters for creating a new folder.
type CreateFolderBody struct {
	ParentFolderID string `json:"parentFolderID" validate:"required"`
	NewFolderName  string `json:"newFolderName" validate:"required"`
} //	@name	CreateFolderBody

// PermissionsParams represents permission settings for a user or share.
type PermissionsParams struct {
	CanView     bool `json:"canView"`
	CanEdit     bool `json:"canEdit"`
	CanDownload bool `json:"canDownload"`
	CanDelete   bool `json:"canDelete"`
} //	@name	PermissionsParams

// AddUserParams represents parameters for adding a user to a share with specific permissions.
type AddUserParams struct {
	PermissionsParams

	Username string `json:"username" validate:"required"`
} //	@name	AddUserParams

// RestoreFilesParams represents parameters for restoring files from backup.
type RestoreFilesParams struct {
	NewParentID string   `json:"newParentID"`
	FileIDs     []string `json:"fileIDs"`
	Timestamp   int64    `json:"timestamp" format:"int64"`
} //	@name	RestoreFilesBody

// RestoreCoreParams represents parameters for restoring a core to a new tower, which shows the code.
type RestoreCoreParams struct {
	Address string `json:"address" validate:"required"`
	Code    string `json:"code" validate:"required"`
} //	@name	RestoreCoreParams

// APIKeyParams represents parameters for creating an API key.
type APIKeyParams struct {
	Name string `json:"name" validate:"required"`
} //	@name	APIKeyParams
