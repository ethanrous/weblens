package file

import (
	"cmp"
	"context"
	"os"
	"syscall"

	"github.com/ethanrous/weblens/models/embedding"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

func (fs *ServiceImpl) removeFileByID(ctx context.Context, fileID string) error {
	context_mod.ToZ(ctx).Log().Trace().Func(func(e *zerolog.Event) {
		e.Msgf("Removing file with id [%s] removed from file tree", fileID)
	})

	fs.treeLock.Lock()
	defer fs.treeLock.Unlock()

	delete(fs.files, fileID)

	return nil
}

// hashContent returns the content ID of what is on the disk at path.
func hashContent(ctx context.Context, path wlfs.Filepath) (string, error) {
	return file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: path}))
}

// keptFiles has the files whose content is in the restore tree by ID, as they were on the disk.
type keptFiles map[string]os.FileInfo

// has reports whether what a file has on the disk is kept.
func (kept keptFiles) has(file *file_model.WeblensFileImpl) bool {
	before := kept[file.ID()]
	onDisk, err := lstat(file.GetPortablePath())

	return err == nil && os.SameFile(before, onDisk) && before.Size() == onDisk.Size() && before.ModTime().Equal(onDisk.ModTime())
}

// add keeps the content of a file. A file that is gone, or a folder on the disk now, has nothing to keep.
func (kept keptFiles) add(ctx context.Context, file *file_model.WeblensFileImpl) error {
	onDisk, err := lstat(file.GetPortablePath())
	if _, skipJournal := ctx.Value(SkipJournalKey).(bool); err == nil && !skipJournal {
		err = keepContent(ctx, file)
	}

	if wlerrors.Is(err, syscall.EISDIR) || wlerrors.Is(err, os.ErrNotExist) && !file.Exists() {
		return nil
	} else if err == nil {
		kept[file.ID()] = onDisk
	}

	return err
}

// keepContent links a file into the restore tree. It corrects the content ID and size of a file that was changed outside of Weblens.
func keepContent(ctx context.Context, file *file_model.WeblensFileImpl) error {
	path, contentID := file.GetPortablePath(), file.GetContentID()

	onDisk, err := stat(path)
	if err != nil {
		return err
	} else if onDisk.Size() == 0 {
		file.SetSize(0)
		file.SetContentID("")

		return nil
	}

	isRecorded, err := history.HasContent(ctx, file.ID(), contentID, onDisk.Size(), onDisk.ModTime())
	if err == nil && !isRecorded {
		contentID, err = hashContent(ctx, path)
	}

	if err != nil {
		return err
	}

	file.SetSize(onDisk.Size())
	file.SetContentID(contentID)

	restorePath := file_model.RestoreDirPath.Child(contentID, false)

	err = link(path, restorePath)
	if !wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
		return err
	}

	inPlace, err := lstat(restorePath)
	if err != nil || os.SameFile(inPlace, onDisk) {
		return err
	}

	sparePath := file_model.RestoreDirPath.Child(contentID+" "+uuid.NewString(), false)

	if inPlaceID, _ := hashContent(ctx, restorePath); inPlaceID != contentID {
		// Other content can be the only copy of a deleted file
		return cmp.Or(rename(restorePath, sparePath), link(path, restorePath))
	} else if inPlace.Mode().IsRegular() && inPlace.Sys().(*syscall.Stat_t).Nlink == 1 {
		return nil
	}

	// A symlink, or a file that also has another path, can change later, so this file replaces it
	return cmp.Or(link(path, sparePath), rename(sparePath, restorePath))
}

func rmFileMedia(ctx context.Context, file *file_model.WeblensFileImpl) error {
	err := media_model.RemoveFileFromMedia(ctx, file.ID())
	if err != nil {
		return err
	}

	if err := embedding.DeleteForSource(ctx, file.ID(), embedding.KindFileChunk); err != nil {
		context_mod.ToZ(ctx).Log().Warn().Err(err).Msgf("Failed to delete embeddings for file %s", file.ID())
	}

	return nil
}
