package jobs

import (
	job_model "github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
)

// RegisterJobs registers all available job handlers with the worker pool.
func RegisterJobs(workerPool *task.WorkerPool) {
	workerPool.RegisterJob(job_model.ScanDirectoryTask, IndexDirectory, task.Options{Priority: task.PriorityMedium})
	workerPool.RegisterJob(job_model.IndexFileTask, IndexFile, task.Options{Priority: task.PriorityHigh})
	workerPool.RegisterJob(job_model.UploadFilesTask, HandleFileUploads, task.Options{Persistent: true, Unique: true, Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.CreateZipTask, CreateZip, task.Options{Persistent: true, Unique: false, Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.BackupTask, DoBackup)
	workerPool.RegisterJob(job_model.CopyFileFromCoreTask, CopyFileFromCore)
	workerPool.RegisterJob(job_model.RestoreCoreTask, RestoreCore)
	workerPool.RegisterJob(job_model.CopyFileToTowerTask, CopyFileToTower)
	workerPool.RegisterJob(job_model.LoadFilesystemTask, LoadAtPath, task.Options{Priority: task.PriorityXHigh})
	workerPool.RegisterJob(job_model.ExtractAndEmbedTask, ExtractAndEmbedFile, task.Options{Priority: task.PriorityBackground})
}
