package file

import (
	"context"
	"io"

	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlfs"
)

// Service provides operations for managing files and folders in the Weblens system.
// It handles file creation, modification, deletion, and retrieval, as well as media caching.
type Service interface {
	AddFile(context context.Context, file ...*WeblensFileImpl) error

	// GetFileByID retrieves a file by its ID
	GetFileByID(ctx context.Context, fileID string) (*WeblensFileImpl, error)

	// GetFileByFilepath retrieves a file by its filepath
	GetFileByFilepath(ctx context.Context, path wlfs.Filepath, dontLoadNew ...bool) (*WeblensFileImpl, error)

	// CreateFile creates a new file
	CreateFile(ctx context.Context, parent *WeblensFileImpl, filename string, data ...[]byte) (*WeblensFileImpl, error)

	// LinkContent creates a new file with a content that the server already has
	LinkContent(ctx context.Context, parent *WeblensFileImpl, filename, contentID string) (*WeblensFileImpl, error)

	// CreateFolder creates a new folder
	CreateFolder(ctx context.Context, parent *WeblensFileImpl, folderName string) (*WeblensFileImpl, error)

	// GetChildren retrieves children of a folder
	GetChildren(ctx context.Context, folder *WeblensFileImpl) ([]*WeblensFileImpl, error)

	// GetChildrenByPath loads children of a folder recursively
	RecursiveEnsureChildrenLoaded(ctx context.Context, folder *WeblensFileImpl) error

	// CreateUserHome creates a home directory for a user
	CreateUserHome(ctx context.Context, user *user_model.User) error

	// IsFileInTrash checks if a file is in the trash
	// IsFileInTrash(file *WeblensFileImpl) bool

	// MoveFiles moves files to a new location
	MoveFiles(ctx context.Context, files []*WeblensFileImpl, destFolder *WeblensFileImpl) error

	// RenameFile renames a file
	RenameFile(ctx context.Context, file *WeblensFileImpl, newName string) error

	// DeleteFiles permanently deletes files
	DeleteFiles(ctx context.Context, files ...*WeblensFileImpl) error

	// GetFileSizes returns the sizes of the files in a folder by name, also of those that are not in the file tree
	GetFileSizes(folder wlfs.Filepath) (map[string]int64, error)

	// StoreContent writes a file into a folder, with its content ID as name
	StoreContent(folder wlfs.Filepath, contentID string, write func(dest io.Writer) error) error

	// FindContent returns the path of a file that has a content
	FindContent(ctx context.Context, contentID string) (wlfs.Filepath, error)

	// GetMediaCacheByFilename retrieves media cache by filename
	GetMediaCacheByFilename(ctx context.Context, filename string) (*WeblensFileImpl, error)

	// GetFileByContentID retrieves a file by its content ID
	GetFileByContentID(ctx context.Context, contentID string) (*WeblensFileImpl, error)

	// NewCacheFile creates a new cache file for media
	NewCacheFile(mediaID string, quality string, pageNum int) (*WeblensFileImpl, error)

	// DeleteCacheFile deletes a cache file
	DeleteCacheFile(ctx context.Context, file *WeblensFileImpl) error

	// GetFolderCover gets the cover for a folder
	// GetFolderCover(folder *WeblensFileImpl) (string, error)

	// SetFolderCover sets the cover for a folder
	// SetFolderCover(folderID string, coverID string) error

	// GetJournalByTree gets the journal for a tree
	// GetJournalByTree(treeName string) fileTree.Journal

	// ResizeDown updates size metadata down the tree
	// ResizeDown(file *WeblensFileImpl, event *fileTree.FileEvent) error

	// ResizeUp updates size metadata up the tree
	// ResizeUp(file *WeblensFileImpl, event *fileTree.FileEvent) error

	// GetThumbsDir gets the thumbnails directory
	// GetThumbsDir() (*WeblensFileImpl, error)

	// NewZip creates a new zip file
	NewZip(ctx context.Context, zipName string) (*WeblensFileImpl, error)

	// GetZip retrieves a zip file by ID
	GetZip(ctx context.Context, id string) (*WeblensFileImpl, error)

	// DeleteZips deletes zip files by ID
	DeleteZips(ctx context.Context) error

	// DeleteZipsWithPrefix deletes the finished zip files whose name starts with prefix
	DeleteZipsWithPrefix(ctx context.Context, prefix string) error
}
