package jobs

import (
	"io"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// CopyFileFromCore copies a content of a core to its restore folder on the backup. Content that the core no longer has is not an error.
func CopyFileFromCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.BackupCoreFileMeta)

	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.WithStack(context_service.ErrNoContext))

		return
	}

	folder, err := getContentFolder(ctx, meta.Core.TowerID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = removeDamagedContent(ctx, meta.Core.TowerID, meta.Content.ID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	_, err = ctx.FileService.WriteContent(ctx, folder, meta.Content.ID, meta.Content.ID, func(dest io.Writer) error {
		return tower_service.DownloadContentFromCore(ctx, meta.Core, meta.Content.ID, dest)
	})
	if wlerrors.Ignore(err, file_model.ErrFileNotFound, file_model.ErrFileAlreadyExists) != nil {
		tsk.Fail(err)

		return
	}

	addCopiedBytes(tsk, meta.Content.Size)
	tsk.Success()
}

// getContentFolder returns the folder for the contents of a core, and creates it for the first one.
func getContentFolder(ctx context_service.AppContext, coreID string) (*file_model.WeblensFileImpl, error) {
	root, err := ctx.FileService.GetFileByID(ctx, file_model.RestoreTreeKey)
	if err != nil {
		return nil, err
	}

	folder, err := ctx.FileService.CreateFolder(ctx, root, coreID)
	if wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		return ctx.FileService.GetFileByFilepath(ctx, root.GetPortablePath().Child(coreID, true))
	}

	return folder, err
}

// removeDamagedContent deletes a content of a core from the backup if it is not what its ID says.
func removeDamagedContent(ctx context_service.AppContext, coreID, contentID string) error {
	content := tower_service.GetContentFile(coreID, contentID)
	if !content.Exists() {
		return nil
	}

	actualID, err := file_model.GenerateContentID(ctx, content)
	if err != nil || actualID == contentID {
		return err
	}

	damaged, err := ctx.FileService.GetFileByFilepath(ctx, content.GetPortablePath())
	if err != nil {
		return err
	}

	return ctx.FileService.DeleteFiles(ctx, damaged)
}
