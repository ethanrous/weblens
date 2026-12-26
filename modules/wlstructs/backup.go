// Package wlstructs provides data transfer objects and API request/response structures.
package wlstructs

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
