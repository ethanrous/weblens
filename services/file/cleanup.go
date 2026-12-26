package file

import (
	"context"
	"os"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/embedding"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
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

// checkContent corrects the content ID and size of a file that was changed outside of Weblens.
// It also makes sure that the restore tree has no other content under that ID.
func checkContent(ctx context.Context, file *file_model.WeblensFileImpl) error {
	onDisk, err := os.Stat(file.GetPortablePath().ToAbsolute())
	if err != nil {
		return file_model.PortableError(wlerrors.Ignore(err, os.ErrNotExist), file.GetPortablePath())
	} else if onDisk.Size() == 0 {
		file.SetSize(0)
		file.SetContentID("")

		return nil
	}

	recorded, err := history.GetFirstActionWithContent(ctx, file.ID(), file.GetContentID())
	if err != nil && !db.IsNotFound(err) {
		return err
	}

	// An upload is recorded with the time it started, but its ID has the second in which it was saved.
	if err != nil || recorded.Size != onDisk.Size() || onDisk.ModTime().After(recorded.ID.Timestamp().Add(time.Second)) {
		contentID, err := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: file.GetPortablePath()}))
		if err != nil {
			return err
		}

		file.SetSize(onDisk.Size())
		file.SetContentID(contentID)
	}

	kept := file_model.RestoreDirPath.Child(file.GetContentID(), false)
	if !isTaken(kept) || isSameFile(file.GetPortablePath(), kept) || hasContent(ctx, kept, file.GetContentID()) {
		return nil
	}

	// The misplaced content can be the only copy of a deleted file
	freePath, err := MakeUniqueChildName(file_model.RestoreDirPath, file.GetContentID(), false)
	if err != nil {
		return err
	}

	return rename(kept, freePath)
}

// linkToRestore links a file into the restore tree, unless its content is there already.
func linkToRestore(ctx context.Context, file *file_model.WeblensFileImpl) error {
	if file.GetContentID() == "" {
		_, err := file_model.GenerateContentID(ctx, file)
		if err != nil {
			return err
		}
	}

	err := link(file.GetPortablePath(), file_model.RestoreDirPath.Child(file.GetContentID(), false))

	return wlerrors.Ignore(err, os.ErrExist)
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
