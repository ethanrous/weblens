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

// BackupChanges tells a backup server which documents of its core changed.
type BackupChanges struct {
	// IDs are the IDs of the documents by collection. A deleted document is listed too.
	IDs map[string][]string `json:"ids"`

	// Position is where the next backup continues. Only the core can read it.
	Position string `json:"position"`

	// IsFull is true if IDs has all documents of the core, and not only the changed ones.
	IsFull bool `json:"isFull"`
} //	@name	BackupChanges

// BackupDocumentsParams names the documents of a collection that a backup server needs.
type BackupDocumentsParams struct {
	Collection string   `json:"collection" validate:"required"`
	IDs        []string `json:"ids" validate:"required"`
} //	@name	BackupDocumentsParams
