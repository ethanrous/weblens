package task

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethanrous/weblens/modules/wlatomic"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/rs/zerolog"
)

// Task represents a unit of work that can be queued and executed by a worker pool.
type Task struct {
	QueueTime  *wlatomic.AtomicValue[time.Time] // required
	StartTime  *wlatomic.AtomicValue[time.Time]
	FinishTime *wlatomic.AtomicValue[time.Time]

	Ctx        context.Context
	ctxMu      sync.RWMutex
	cancelFunc context.CancelCauseFunc

	timeout  time.Time
	metadata Metadata

	err error

	taskPool      *Pool
	childTaskPool *Pool
	work          job
	result        Result

	// Function to be run to clean up when the task completes, only if the task is successful
	postAction func(result Result)

	// Function to run whenever the task results update
	resultsCallback func(result Result)

	taskID     string
	jobName    string
	requester  string
	queueState *wlatomic.AtomicValue[QueueState]

	exitStatus *wlatomic.AtomicValue[ExitStatus] // "success", "error" or "canceled"

	// Function to be run to clean up when the task completes, no matter the exit status
	cleanups []HandlerFunc

	// Function to be run to clean up if the task errors
	errorCleanups []HandlerFunc

	updateMu   sync.RWMutex
	resultsMu  sync.RWMutex
	metadataMu sync.RWMutex

	timerLock sync.RWMutex

	waitChan     chan struct{}
	waitChanOnce sync.Once

	// firstResultChan is closed the first time SetResult is invoked, so
	// callers waiting on early task progress can unblock without polling.
	firstResultChan chan struct{}
	firstResultOnce sync.Once

	// stopShutdownLink releases the context.AfterFunc registration (see
	// WorkerPool.DispatchJob) that links a detached global-pool task's context
	// to the worker pool's shutdown. Nil for non-global tasks.
	stopShutdownLink     func() bool
	stopShutdownLinkOnce sync.Once

	WorkerID int64

	// workerReplaced ends the worker of this task when the task is done.
	workerReplaced atomic.Bool
}

// Priority constants for task scheduling. Higher values run first.
const (
	PriorityBackground = -1  // background tasks that should always be starved by other work, such as media embed, cleanup, etc.
	PriorityDefault    = 1   // Directory indexing, etc., should wait for other work to complete, but should run before background tasks
	PriorityMedium     = 2   // file scans - drain ahead of their parent directory scans
	PriorityHigh       = 3   // single-file indexing - runs ahead of directory scans, never starved by background work
	PriorityXHigh      = 999 // user-facing work (uploads, filesystem load)
)

// Options specifies configuration options for task behavior.
type Options struct {
	// Persistent indicates whether the task should persist after completion.
	// If true, the task's state and results will be saved in the pool to avoid recomputation.
	// If false, the task will be removed from memory after it has completed, and if the same task is
	// queued again (assuming the Unique flag is false), it will be recomputed from scratch.
	Persistent bool

	// Unique indicates whether the task should be unique in the queue.
	// If true, duplicate tasks (based on metadata string) will not be added to the queue, and instead the existing
	// task with matching metadata will be returned. Otherwise, multiple tasks with the same metadata can coexist in the queue.
	Unique bool

	// Priority indicates the priority of the task in the queue. Higher priority tasks are executed before lower priority ones. Larger numbers indicate higher priority.
	// 0 is reserved to mean "unspecified": RegisterJob resolves it to PriorityDefault, so a literal priority of 0 cannot be assigned.
	Priority int
}

// QueueState represents the current state of a task in the queue.
type QueueState int

// Task queue state constants.
const (
	Created QueueState = iota
	InQueue
	Executing
	Sleeping
	Exited
)

func (q QueueState) String() string {
	switch q {
	case Created:
		return "Created"
	case InQueue:
		return "InQueue"
	case Executing:
		return "Executing"
	case Sleeping:
		return "Sleeping"
	case Exited:
		return "Exited"
	default:
		return "Unknown"
	}
}

// ID returns the unique identifier of the task.
func (t *Task) ID() string {
	return t.taskID
}

// Log returns the logger associated with the task.
func (t *Task) Log() *zerolog.Logger {
	t.ctxMu.RLock()
	defer t.ctxMu.RUnlock()

	return wlog.FromContext(t.Ctx)
}

// JobName returns the name of the job this task is executing.
func (t *Task) JobName() string {
	t.updateMu.RLock()
	defer t.updateMu.RUnlock()

	return t.jobName
}

// Requester returns the username from the request that dispatched the task, or an empty string if there was no request.
func (t *Task) Requester() string {
	return t.requester
}

// GetTaskPool returns the task pool this task belongs to.
func (t *Task) GetTaskPool() *Pool {
	t.updateMu.RLock()
	defer t.updateMu.RUnlock()

	return t.taskPool
}

// GetWorkerID returns the ID of the worker executing this task.
func (t *Task) GetWorkerID() int {
	t.updateMu.RLock()
	defer t.updateMu.RUnlock()

	return int(t.WorkerID)
}

// ReplaceWorker starts another worker in place of the one that runs this task, which then ends with the task.
// Call it from inside of a task that is about to wait, so the count of workers that are free to run tasks stays the same.
func (t *Task) ReplaceWorker() {
	if t.workerReplaced.CompareAndSwap(false, true) {
		t.GetTaskPool().GetWorkerPool().execWorker()
	}
}

// GetChildTaskPool returns the child task pool, if any.
func (t *Task) GetChildTaskPool() *Pool {
	t.updateMu.RLock()
	defer t.updateMu.RUnlock()

	return t.childTaskPool
}

// SetChildTaskPool sets the child task pool for this task.
func (t *Task) SetChildTaskPool(pool *Pool) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.childTaskPool = pool
}

// Status returns a boolean representing if a task has completed, and a string describing its exit type, if completed.
func (t *Task) Status() (bool, ExitStatus) {
	return t.queueState.Load() == Exited, t.exitStatus.Load()
}

// GetStartTime returns the time when the task started executing.
func (t *Task) GetStartTime() time.Time {
	return t.StartTime.Load()
}

// GetFinishTime returns the time when the task finished executing.
func (t *Task) GetFinishTime() time.Time {
	return t.FinishTime.Load()
}

// GetQueueTime returns the time when the task was queued.
func (t *Task) GetQueueTime() time.Time {
	return t.QueueTime.Load()
}

// Wait Block until a task is finished. "Finished" can define success, failure, or cancel
func (t *Task) Wait() {
	if t == nil {
		return
	}

	if t.QueueState() == Exited {
		return
	}

	<-t.waitChan
}

// Cancel - Unknowable if this is the last operation of a task, so t.success()
// and t.error() will not have an effect after a task is cancelled.
//
// Cancellations are always external to the task. From within the
// body of the task, either error or success should be called.
// If a task finds itself not required to continue, and should exit early,
// success should be returned instead of cancel.
func (t *Task) Cancel() {
	t.cancel(ErrTaskCanceled)
}

// GetResult returns the task result.
func (t *Task) GetResult() Result {
	return t.GetResults()
}

// GetResults returns a copy of the task result.
func (t *Task) GetResults() Result {
	t.resultsMu.RLock()
	defer t.resultsMu.RUnlock()

	if t.result == nil {
		t.resultsMu.RUnlock()
		t.resultsMu.Lock()

		if t.result == nil {
			t.result = Result{}
		}

		t.resultsMu.Unlock()
		t.resultsMu.RLock()
	}

	return maps.Clone(t.result)
}

// GetMeta returns the task metadata.
func (t *Task) GetMeta() Metadata {
	return t.metadata
}

// FormatMetadata returns the task metadata as a result map, or nil if there is no metadata.
// It is safe to call concurrently with Manipulate, which mutates the metadata of a running task.
func (t *Task) FormatMetadata() map[string]any {
	t.metadataMu.RLock()
	defer t.metadataMu.RUnlock()

	if t.metadata == nil {
		return nil
	}

	return t.metadata.FormatToResult().ToMap()
}

/*
Manipulate is used to change the metadata of a task while it is running.
This can be useful to have a task be waiting for input from a client,
and this function can be used to send that data to the task via a chan, for example.
*/
func (t *Task) Manipulate(fn func(meta Metadata) error) error {
	t.metadataMu.Lock()
	defer t.metadataMu.Unlock()

	return fn(t.metadata)
}

// ReqNoErr is a wrapper around t.Fail, but only fails if the error is not nil
func (t *Task) ReqNoErr(err error) {
	if err == nil {
		return
	}

	t.Fail(err)
}

// Fail will set the error on the task, and then panic with ErrTaskError, which informs the worker recovery
// function to exit the task with the error that is set, and not treat it as a real panic.
func (t *Task) Fail(err error) {
	if err == nil {
		panic(wlerrors.Errorf("Trying to fail task with nil error"))
	}

	t.error(err)
	panic(ErrTaskError)
}

// SetPostAction takes a function to be run after the task has successfully completed
// with the task results as the input of the function
func (t *Task) SetPostAction(action func(Result)) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	// If the task has already completed, run the post task in this thread instead
	switch t.exitStatus.Load() {
	case TaskSuccess:
		action(t.result)
	case TaskNoStatus:
		t.postAction = action
	}
}

// SetErrorCleanup works the same as t.SetCleanup(), but only runs if the task errors
func (t *Task) SetErrorCleanup(cleanup HandlerFunc) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.errorCleanups = append(t.errorCleanups, cleanup)
}

// SetCleanup takes a function to be run after the task has completed, no matter the exit status.
// Many cleanup functions can be registered to run in sequence after the task completes. The cleanup
// functions are run in the order they are registered.
// Modifications to the task state should not be made in the cleanup functions (i.e. read-only), as the task has already completed, and may result in a deadlock.
// If the task has already completed, this function will NOT be called. Therefore, it is only safe to call SetCleanup() from inside of a task handler.
// If you want to register a function from outside the task handler, or to run after the task has completed successfully, use t.SetPostAction() instead.
func (t *Task) SetCleanup(cleanup HandlerFunc) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.cleanups = append(t.cleanups, cleanup)
}

// ReadError returns the error that caused the task to fail, or the reason it was canceled, if any.
func (t *Task) ReadError() error {
	t.updateMu.RLock()
	defer t.updateMu.RUnlock()

	switch t.err.(type) {
	case nil:
		return nil
	case error:
		return t.err
	default:
		return wlerrors.Errorf("%s", t.err)
	}
}

// Success marks the task as successfully completed. A task that has already ended keeps its status.
func (t *Task) Success(msg ...any) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	if t.exitStatus.Load() != TaskNoStatus {
		return
	}

	t.exit(TaskSuccess)

	if len(msg) != 0 {
		t.Log().Info().Msgf("Task succeeded with a message: %s", fmt.Sprint(msg...))
	}
}

// QueueState returns the current queue state of the task.
func (t *Task) QueueState() QueueState {
	return t.queueState.Load()
}

// SetQueueState sets the queue state of the task. A task that has already ended stays Exited.
func (t *Task) SetQueueState(s QueueState) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	if t.exitStatus.Load() == TaskNoStatus {
		t.queueState.Set(s)
	}
}

// SetTimeout sets a timeout for the task.
func (t *Task) SetTimeout(timeout time.Time) {
	t.timerLock.Lock()
	defer t.timerLock.Unlock()

	if timeout.Before(time.Now()) || timeout.Before(t.timeout) {
		return
	}

	t.timeout = timeout
	wp := t.GetTaskPool().GetWorkerPool()
	wp.AddHit(timeout, t)
	t.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Setting timeout for task [%s] to [%s]", t.ID(), timeout) })
}

// ClearTimeout clears the task timeout.
func (t *Task) ClearTimeout() {
	t.timerLock.Lock()
	defer t.timerLock.Unlock()

	t.timeout = time.Unix(0, 0)
	t.Log().Trace().Func(func(e *zerolog.Event) { e.Msg("Clearing timeout") })
}

// GetTimeout returns the task timeout.
func (t *Task) GetTimeout() time.Time {
	t.timerLock.RLock()
	defer t.timerLock.RUnlock()

	return t.timeout
}

// OnResult installs a callback function that is called every time the task result is set
func (t *Task) OnResult(callback func(Result)) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.resultsCallback = callback
}

// ClearOnResult removes the result callback.
func (t *Task) ClearOnResult() {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.resultsCallback = nil
}

// SetResult sets the task result.
func (t *Task) SetResult(results Result) {
	t.resultsMu.Lock()

	if t.result == nil {
		t.result = results
	} else {
		maps.Copy(t.result, results)
	}

	t.Log().Trace().Func(func(e *zerolog.Event) {
		e.Interface("result", results).Msgf("Task [%s][%s] updated its result", t.taskID, t.jobName)
	})

	t.firstResultOnce.Do(func() {
		if t.firstResultChan != nil {
			close(t.firstResultChan)
		}
	})

	if t.resultsCallback != nil {
		resultClone := maps.Clone(t.result)
		t.resultsMu.Unlock()
		t.resultsCallback(resultClone)

		return
	}

	t.resultsMu.Unlock()
}

// FirstResultChan returns a channel that is closed the first time the task's
// result is set via SetResult. Callers can use it as a readiness signal to
// avoid polling for early task progress. The channel is created with the task
// and never re-opened - once closed it stays closed for the task's lifetime.
func (t *Task) FirstResultChan() <-chan struct{} {
	return t.firstResultChan
}

// AtomicSetResult atomically updates the task result using the provided function.
func (t *Task) AtomicSetResult(fn func(Result) Result) {
	t.resultsMu.Lock()

	if t.result == nil {
		t.result = Result{}
	}

	t.result = fn(t.result)

	t.Log().Trace().Func(func(e *zerolog.Event) {
		e.Interface("result", t.result).Msgf("Task [%s][%s] atomically updated its result", t.taskID, t.jobName)
	})

	if t.resultsCallback != nil {
		resultClone := maps.Clone(t.result)
		t.resultsMu.Unlock()
		t.resultsCallback(resultClone)

		return
	}

	t.resultsMu.Unlock()
}

// ExeTime returns the execution duration of the task.
func (t *Task) ExeTime() time.Duration {
	if t.FinishTime.Load().IsZero() {
		return time.Since(t.StartTime.Load())
	}

	return t.FinishTime.Load().Sub(t.StartTime.Load())
}

// QueueTimeDuration returns how long the task waited in the queue.
func (t *Task) QueueTimeDuration() time.Duration {
	if t.StartTime.Load().IsZero() {
		return time.Since(t.QueueTime.Load())
	}

	return t.StartTime.Load().Sub(t.QueueTime.Load())
}

func (t *Task) setCtx(ctx context.Context) {
	t.ctxMu.Lock()
	defer t.ctxMu.Unlock()

	t.Ctx = ctx
}

func (t *Task) setWorkerID(workerID int64) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.WorkerID = workerID
}

func (t *Task) setTaskPoolInternal(pool *Pool) {
	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	t.taskPool = pool

	t.Log().UpdateContext(func(c zerolog.Context) zerolog.Context {
		return c.Str("task_pool", pool.ID())
	})
}

// cancel ends the task as canceled, with the reason as its error.
func (t *Task) cancel(reason error) {
	t.Log().Trace().Msgf("Cancelling task T[%s]", t.taskID)

	t.updateMu.Lock()
	defer t.updateMu.Unlock()

	if t.exitStatus.Load() == TaskNoStatus {
		t.err = reason
		t.exit(TaskCanceled)
	}

	t.cancelFunc(reason)

	if t.childTaskPool != nil {
		t.childTaskPool.Cancel()
	}
}

// Set the error of the task. This *should* be the last operation performed before returning from the
// However, sometimes that is not possible, so we must check if the task has been canceled before setting
// the error, as errors occurring inside the task body, after a task is canceled, are not valid.
func (t *Task) error(err error) {
	t.updateMu.Lock()

	// If we have already called cancel, do not set any error
	// E.g. A file is being moved, so we cancel all tasks on it,
	// and move it in the filesystem. The task goes to find the file, it can't (because it was moved)
	// and throws this error. Now we are here and we realize the task was canceled, so that error is not valid
	if t.queueState.Load() == Exited {
		t.updateMu.Unlock()

		return
	}

	t.Log().Error().CallerSkipFrame(2).Stack().Err(err).Msgf("A task encountered an error")

	t.cancelFunc(err)

	t.err = err

	t.exit(TaskError)

	t.updateMu.Unlock()
}

// exit ends the task. The caller must hold updateMu.
// It sets the queue state last, so a task in the Exited state always has a finish time and an exit status.
func (t *Task) exit(status ExitStatus) {
	if t.FinishTime.Load().IsZero() {
		t.FinishTime.Set(time.Now())
	}

	t.exitStatus.Set(status)
	t.queueState.Set(Exited)
}

func globbyHash(charLimit int, dataToHash ...any) string {
	h := sha256.New()

	s := fmt.Sprint(dataToHash...)
	h.Write([]byte(s))

	return base64.URLEncoding.EncodeToString(h.Sum(nil))[:charLimit]
}

// closeWaitChan closes waitChan exactly once, so a task torn down through more
// than one path (e.g. a reaper cancellation racing the scheduler dropping the
// same queued task) cannot panic on a double close.
func (t *Task) closeWaitChan() {
	t.waitChanOnce.Do(func() {
		close(t.waitChan)
	})
}

// releaseShutdownLink stops the context.AfterFunc registration exactly once, so
// a finished task doesn't stay registered against the worker pool's
// process-lifetime context until shutdown. Safe to call on tasks that never
// registered one.
func (t *Task) releaseShutdownLink() {
	t.stopShutdownLinkOnce.Do(func() {
		if t.stopShutdownLink != nil {
			t.stopShutdownLink()
		}
	})
}
