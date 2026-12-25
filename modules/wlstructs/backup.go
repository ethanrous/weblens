// Package wlstructs provides data transfer objects and API request/response structures.
package wlstructs

// BackupInfo represents the complete state of a backup archive.
type BackupInfo struct {
	FileHistory []FileActionInfo
	Users       []UserInfoArchive
	Instances   []TowerInfo
	Tokens      []TokenInfo

	// ActionCount is the number of actions in the whole history of the core, even when FileHistory is only a part of it.
	ActionCount int
} //	@name	BackupInfo
