package jobs

import (
	"maps"
	"strings"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	job_model "github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

type extSize struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}

// GatherFilesystemStats collects statistics about file sizes grouped by extension in a directory tree.
func GatherFilesystemStats(tsk *task.Task) {
	meta := tsk.GetMeta().(job.FsStatMeta)

	filetypeSizeMap := map[string]int64{}
	folderCount := 0

	// media := dataStore.GetMediaDir()
	// external := dataStore.GetExternalDir()
	// dataStore.ResizeDown(media)

	sizeFunc := func(wf *file_model.WeblensFileImpl) error {
		if wf.IsDir() {
			folderCount++

			return nil
		}

		filename := wf.GetPortablePath().Filename()
		index := strings.LastIndex(filename, ".")

		size := wf.Size()
		if index == -1 {
			filetypeSizeMap["other"] += size
		} else {
			filetypeSizeMap[filename[index+1:]] += size
		}

		return nil
	}

	err := meta.RootDir.RecursiveMap(sizeFunc)
	if err != nil {
		tsk.ReqNoErr(err)
	}

	returned := make([]extSize, 0, len(filetypeSizeMap))
	for name, value := range maps.All(filetypeSizeMap) {
		returned = append(returned, extSize{Name: name, Value: value})
	}

	// freeSpace := dataStore.GetFreeSpace(meta.rootDir.GetAbsPath())
	freeSpace := 0

	tsk.SetResult(task.Result{"sizesByExtension": returned, "bytesFree": freeSpace})
	tsk.Success()
}

// RegisterJobs registers all available job handlers with the worker pool.
func RegisterJobs(workerPool *task.WorkerPool) {
	workerPool.RegisterJob(job_model.ScanDirectoryTask, IndexDirectory, task.Options{Priority: task.PriorityMedium})
	workerPool.RegisterJob(job_model.IndexFileTask, IndexFile, task.Options{Priority: task.PriorityHigh})
	workerPool.RegisterJob(job_model.UploadFilesTask, HandleFileUploads, task.Options{Persistent: true, Unique: true, Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.CreateZipTask, CreateZip, task.Options{Persistent: true, Unique: false, Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.GatherFsStatsTask, GatherFilesystemStats)
	workerPool.RegisterJob(job_model.BackupTask, DoBackup)
	workerPool.RegisterJob(job_model.CopyFileFromCoreTask, CopyFileFromCore)
	workerPool.RegisterJob(job_model.RestoreCoreTask, RestoreCore)
	workerPool.RegisterJob(job_model.LoadFilesystemTask, LoadAtPath, task.Options{Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.ExtractAndEmbedTask, ExtractAndEmbedFile, task.Options{Priority: task.PriorityBackground})
}

// endSubscriptions unsubscribes all clients from an ended task, after its last messages. The next task with the same ID can belong to other users.
func endSubscriptions(ctx context_service.AppContext, tsk *task.Task) {
	end := time.Now()

	ctx.ClientService.Flush(tsk.Ctx)

	err := ctx.ClientService.UnsubscribeAllByID(tsk.Ctx, tsk.ID(), websocket_mod.TaskSubscribe, end)
	if err != nil {
		tsk.Log().Error().Stack().Err(err).Msg("Failed to unsubscribe from task")
	}
}
