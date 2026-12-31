// Package job defines task identifiers for various background jobs in the Weblens system.
package job

const (
	// ScanDirectoryTask is the task identifier for scanning a directory.
	ScanDirectoryTask = "scan_directory"
	// IndexFileTask is the task identifier for scanning a file.
	IndexFileTask = "index_file"
	// UploadFilesTask is the task identifier for uploading files.
	UploadFilesTask = "write_file"
	// CreateZipTask is the task identifier for creating a zip archive.
	CreateZipTask = "create_zip"
	// BackupTask is the task identifier for performing a backup.
	BackupTask = "do_backup"
	// LoadFilesystemTask is the task identifier for loading the filesystem.
	LoadFilesystemTask = "load_filesystem"
	// CopyFileFromCoreTask is the task identifier for copying a file from core.
	CopyFileFromCoreTask = "copy_file_from_core"
	// RestoreCoreTask is the task identifier for restoring a core instance.
	RestoreCoreTask = "restore_core"
	// CopyFileToTowerTask is the task identifier for copying a file of a core to a new tower.
	CopyFileToTowerTask = "copy_file_to_tower"
	// ExtractAndEmbedTask is the task identifier for extracting file text and writing per-chunk embeddings.
	ExtractAndEmbedTask = "extract_and_embed"
)
