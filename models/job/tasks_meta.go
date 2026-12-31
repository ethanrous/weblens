package job

import (
	"encoding/json"
	"fmt"
	"hash"
	"slices"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	share_model "github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"

	"github.com/ethanrous/weblens/modules/wlerrors"
	slices_mod "github.com/ethanrous/weblens/modules/wlslices"
	"github.com/rs/zerolog/log"
)

// IndexMeta holds metadata for file scanning tasks.
type IndexMeta struct {
	File         *file_model.WeblensFileImpl
	PartialMedia *media_model.Media
	ForceReIndex bool

	FileBytes []byte
}

// MetaString returns a JSON string representation of the scan metadata.
func (m IndexMeta) MetaString() string {
	data := map[string]any{
		"JobName":      m.JobName(),
		"FileIds":      m.File.ID(),
		"ForceReIndex": m.ForceReIndex,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("Could not marshal scan metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the scan metadata to a task result.
func (m IndexMeta) FormatToResult() task.Result {
	return task.Result{
		"filename": m.File.GetPortablePath(),
	}
}

// JobName returns the appropriate job name based on whether the file is a directory.
func (m IndexMeta) JobName() string {
	if m.File.IsDir() {
		return ScanDirectoryTask
	}

	return IndexFileTask
}

// Verify checks that the scan metadata contains all required fields.
func (m IndexMeta) Verify() error {
	if m.File == nil {
		return wlerrors.New("no file in scan metadata")
	}

	return nil
}

// ZipMeta holds metadata for zip file creation tasks.
type ZipMeta struct {
	Files []*file_model.WeblensFileImpl
}

// MetaString returns a unique identifier for the files in the zip. Users who request the same files at the same time share one task.
func (m ZipMeta) MetaString() string {
	ids := slices_mod.Map(
		m.Files, func(f *file_model.WeblensFileImpl) string {
			return f.ID()
		},
	)

	slices.Sort(ids)

	idsString, err := json.Marshal(ids)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("could not marshal zip metadata")

		return ""
	}

	return CreateZipTask + string(idsString)
}

// FormatToResult converts the zip metadata to a task result.
func (m ZipMeta) FormatToResult() task.Result {
	return task.Result{
		"filenames": slices_mod.Map(
			m.Files, func(f *file_model.WeblensFileImpl) string {
				return f.GetPortablePath().ToPortable()
			},
		),
	}
}

// JobName returns the job name for zip creation tasks.
func (m ZipMeta) JobName() string {
	return CreateZipTask
}

// Verify checks that the zip metadata contains all required fields.
func (m ZipMeta) Verify() error {
	if len(m.Files) == 0 {
		return wlerrors.New("no files in zip metadata")
	}

	return nil
}

// FileChunk represents a chunk of file data during upload.
type FileChunk struct {
	NewFile *file_model.WeblensFileImpl
	FileID  string

	// Total is the size of the whole file.
	Total int64

	// Chunk holds the bytes that follow the previous chunk of the file.
	Chunk []byte
}

// UploadFilesMeta holds metadata for file upload tasks.
type UploadFilesMeta struct {
	// ChunkStream has no buffer, so a chunk is only sent when the upload job takes it.
	ChunkStream chan FileChunk

	// Activity receives a value when bytes of a chunk arrive. The upload ends after IdleTimeout without any.
	Activity    chan struct{}
	IdleTimeout time.Duration

	// BytesReceived counts the bytes received for each file in the upload. Use it only inside Task.Manipulate.
	BytesReceived map[string]int64

	User         *user_model.User
	Share        *share_model.FileShare
	RootFolderID string
	ChunkSize    int64
}

// MetaString returns a string representation of the upload metadata.
func (m UploadFilesMeta) MetaString() string {
	return fmt.Sprintf("%s%s%d", UploadFilesTask, m.RootFolderID, m.ChunkSize)
}

// FormatToResult converts the upload metadata to a task result.
func (m UploadFilesMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for file upload tasks.
func (m UploadFilesMeta) JobName() string {
	return UploadFilesTask
}

// Verify checks that the upload metadata contains all required fields.
func (m UploadFilesMeta) Verify() error {
	if m.ChunkStream == nil {
		return wlerrors.New("no chunk stream in upload metadata")
	} else if m.RootFolderID == "" {
		return wlerrors.New("no root folder in upload metadata")
	} else if m.ChunkSize == 0 {
		return wlerrors.New("no chunk size in upload metadata")
	} else if m.User == nil {
		return wlerrors.New("no user in upload metadata")
	}

	return nil
}

// FileUploadProgress tracks the progress of a file upload operation.
type FileUploadProgress struct {
	Hash          hash.Hash
	File          *file_model.WeblensFileImpl
	BytesWritten  int64
	FileSizeTotal int64
}

// BackupMeta holds metadata for backup tasks.
type BackupMeta struct {
	Core tower.Instance
}

// MetaString returns a JSON string representation of the backup metadata.
func (m BackupMeta) MetaString() string {
	data := map[string]any{
		"JobName":  BackupTask,
		"remoteID": m.Core.TowerID,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("could not marshal backup metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the backup metadata to a task result.
func (m BackupMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for backup tasks.
func (m BackupMeta) JobName() string {
	return BackupTask
}

// Verify checks that the backup metadata contains all required fields.
func (m BackupMeta) Verify() error {
	if m.Core.TowerID == "" {
		return wlerrors.New("no core id in backup metadata")
	}

	return nil
}

// RestoreCoreMeta holds metadata for core restoration tasks.
type RestoreCoreMeta struct {
	Core tower.Instance

	// Target is the new tower, with the code of the restore as key
	Target tower.Instance
}

// MetaString returns a JSON string representation of the restore core metadata.
func (m RestoreCoreMeta) MetaString() string {
	data := map[string]any{
		"JobName":  RestoreCoreTask,
		"remoteID": m.Core.TowerID,
		"address":  m.Target.Address,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("could not marshal restore core metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the restore core metadata to a task result.
func (m RestoreCoreMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for core restoration tasks.
func (m RestoreCoreMeta) JobName() string {
	return RestoreCoreTask
}

// Verify checks that the restore core metadata contains all required fields.
func (m RestoreCoreMeta) Verify() error {
	if m.Core.TowerID == "" {
		return wlerrors.New("no core in restore core metadata")
	}

	if m.Target.Address == "" {
		return wlerrors.New("no address in restore core metadata")
	}

	return nil
}

// LoadFilesystemMeta holds metadata for filesystem loading tasks.
type LoadFilesystemMeta struct {
	File *file_model.WeblensFileImpl
}

// MetaString returns a JSON string representation of the filesystem loading metadata.
func (m LoadFilesystemMeta) MetaString() string {
	data := map[string]any{
		"JobName": LoadFilesystemTask,
		"fileID":  m.File.ID(),
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("Could not marshal hasher metadata")
	}

	return string(bs)
}

// FormatToResult converts the filesystem loading metadata to a task result.
func (m LoadFilesystemMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for filesystem loading tasks.
func (m LoadFilesystemMeta) JobName() string {
	return LoadFilesystemTask
}

// Verify checks that the filesystem loading metadata contains all required fields.
func (m LoadFilesystemMeta) Verify() error {
	return nil
}

// BackupCoreFileMeta holds metadata for backup core file copying tasks.
type BackupCoreFileMeta struct {
	Core    tower.Instance
	Content history.Content
}

// MetaString returns a JSON string representation of the backup core file metadata.
func (m BackupCoreFileMeta) MetaString() string {
	data := map[string]any{
		"JobName":   CopyFileFromCoreTask,
		"coreID":    m.Core.TowerID,
		"contentID": m.Content.ID,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("could not marshal backup core metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the backup core file metadata to a task result.
func (m BackupCoreFileMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for backup core file copying tasks.
func (m BackupCoreFileMeta) JobName() string {
	return CopyFileFromCoreTask
}

// Verify checks that the backup core file metadata contains all required fields.
func (m BackupCoreFileMeta) Verify() error {
	if m.Core.TowerID == "" {
		return wlerrors.New("no core id in backup core metadata")
	}

	if m.Content.ID == "" {
		return wlerrors.New("no content id in backup core metadata")
	}

	return nil
}

// RestoreCoreFileMeta holds metadata for restore core file copying tasks.
type RestoreCoreFileMeta struct {
	Core    tower.Instance
	Target  tower.Instance
	Content history.Content
}

// MetaString returns a JSON string representation of the restore core file metadata.
func (m RestoreCoreFileMeta) MetaString() string {
	data := map[string]any{
		"JobName":   CopyFileToTowerTask,
		"coreID":    m.Core.TowerID,
		"address":   m.Target.Address,
		"contentID": m.Content.ID,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("could not marshal restore core file metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the restore core file metadata to a task result.
func (m RestoreCoreFileMeta) FormatToResult() task.Result {
	return task.Result{}
}

// JobName returns the job name for restore core file copying tasks.
func (m RestoreCoreFileMeta) JobName() string {
	return CopyFileToTowerTask
}

// Verify checks that the restore core file metadata contains all required fields.
func (m RestoreCoreFileMeta) Verify() error {
	if m.Core.TowerID == "" {
		return wlerrors.New("no core id in restore core file metadata")
	}

	if m.Target.Address == "" {
		return wlerrors.New("no address in restore core file metadata")
	}

	if m.Content.ID == "" {
		return wlerrors.New("no content id in restore core file metadata")
	}

	return nil
}

// ExtractAndEmbedMeta holds metadata for extract-and-embed tasks.
type ExtractAndEmbedMeta struct {
	File         *file_model.WeblensFileImpl
	ForceReIndex bool
}

// MetaString returns a JSON string representation of the extract-and-embed metadata.
func (m ExtractAndEmbedMeta) MetaString() string {
	data := map[string]any{
		"JobName":      ExtractAndEmbedTask,
		"FileId":       m.File.ID(),
		"ForceReIndex": m.ForceReIndex,
	}

	bs, err := json.Marshal(data)
	if err != nil {
		err = wlerrors.WithStack(err)
		log.Error().Stack().Err(err).Msg("Could not marshal extract-and-embed metadata")

		return ""
	}

	return string(bs)
}

// FormatToResult converts the extract-and-embed metadata to a task result.
func (m ExtractAndEmbedMeta) FormatToResult() task.Result {
	return task.Result{
		"filename": m.File.GetPortablePath(),
	}
}

// JobName returns the job name for extract-and-embed tasks.
func (m ExtractAndEmbedMeta) JobName() string {
	return ExtractAndEmbedTask
}

// Verify checks that the extract-and-embed metadata contains all required fields.
func (m ExtractAndEmbedMeta) Verify() error {
	if m.File == nil {
		return wlerrors.New("no file in extract-and-embed metadata")
	}

	return nil
}
