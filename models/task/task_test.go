package task_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/task"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uniqueMeta is a task.Metadata whose MetaString is unique per instance, so
// every dispatched task gets a distinct task ID and actually lands in the queue
// (rather than collapsing onto an existing task ID).
type uniqueMeta struct {
	jobName  string
	uniqueID string
}

func (m uniqueMeta) JobName() string             { return m.jobName }
func (m uniqueMeta) MetaString() string          { return m.jobName + ":" + m.uniqueID }
func (m uniqueMeta) FormatToResult() task.Result { return task.Result{} }
func (m uniqueMeta) Verify() error               { return nil }

var uniqueMetaCounter atomic.Int64

func newUniqueMeta(jobName string) task.Metadata {
	return uniqueMeta{jobName: jobName, uniqueID: fmt.Sprintf("%d", uniqueMetaCounter.Add(1))}
}

var intentionalFailure = wlerrors.Errorf("intentional failure for testing")

func TestTask_ID(t *testing.T) {
	t.Run("returns task ID", func(t *testing.T) {
		tsk := task.NewTestTask("test-id-123", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		assert.Equal(t, "test-id-123", tsk.ID())
	})
}

func TestTask_JobName(t *testing.T) {
	t.Run("returns job name", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "ScanDirectory", 0, task.TaskSuccess, nil, time.Now())

		assert.Equal(t, "ScanDirectory", tsk.JobName())
	})

	t.Run("is thread-safe", func(_ *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		var wg sync.WaitGroup

		for range 100 {
			wg.Go(func() {
				_ = tsk.JobName()
			})
		}

		wg.Wait()
	})
}

func TestTask_GetWorkerID(t *testing.T) {
	t.Run("returns worker ID", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 42, task.TaskSuccess, nil, time.Now())

		assert.Equal(t, 42, tsk.GetWorkerID())
	})

	t.Run("returns 0 for unassigned worker", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		assert.Equal(t, 0, tsk.GetWorkerID())
	})
}

func TestTask_Status(t *testing.T) {
	t.Run("returns complete for exited task with success", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})

	t.Run("returns error status for failed task", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskError, nil, time.Now())

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskError, status)
	})

	t.Run("returns canceled status for canceled task", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskCanceled, nil, time.Now())

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskCanceled, status)
	})
}

func TestTask_QueueState(t *testing.T) {
	t.Run("returns Exited state for completed task", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		assert.Equal(t, task.Exited, tsk.QueueState())
	})
}

func TestTask_Wait(t *testing.T) {
	t.Run("returns immediately for nil task", func(t *testing.T) {
		var tsk *task.Task

		// Should not panic or block
		assert.NotPanics(t, func() {
			tsk.Wait()
		})
	})

	t.Run("returns immediately for exited task", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		done := make(chan bool)

		go func() {
			tsk.Wait()

			done <- true
		}()

		select {
		case <-done:
			// Success
		case <-time.After(1 * time.Second):
			t.Error("Wait should have returned immediately")
		}
	})
}

func TestTask_GetResults(t *testing.T) {
	t.Run("returns empty result for task without result", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		result := tsk.GetResults()
		assert.NotNil(t, result)
		assert.Empty(t, result)
	})

	t.Run("returns set result", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, task.Result{"key": "value", "count": 42}, time.Now())

		result := tsk.GetResults()
		assert.Equal(t, "value", result["key"])
		assert.Equal(t, 42, result["count"])
	})
}

func TestTask_GetResult(t *testing.T) {
	t.Run("returns same as GetResults", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, task.Result{"key": "value"}, time.Now())

		result := tsk.GetResult()
		results := tsk.GetResults()

		assert.Equal(t, results["key"], result["key"])
	})
}

func TestTask_SetResult(t *testing.T) {
	t.Run("sets result", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		tsk.SetResult(task.Result{"key": "value"})

		result := tsk.GetResults()
		assert.Equal(t, "value", result["key"])
	})

	t.Run("merges with existing result", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, task.Result{"existing": "data"}, time.Now())

		tsk.SetResult(task.Result{"new": "value"})

		result := tsk.GetResults()
		assert.Equal(t, "data", result["existing"])
		assert.Equal(t, "value", result["new"])
	})

	t.Run("overwrites existing keys", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, task.Result{"key": "old"}, time.Now())

		tsk.SetResult(task.Result{"key": "new"})

		result := tsk.GetResults()
		assert.Equal(t, "new", result["key"])
	})

	t.Run("calls result callback if set", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		callbackCalled := false

		var callbackResult task.Result

		tsk.OnResult(func(result task.Result) {
			callbackCalled = true
			callbackResult = result
		})

		tsk.SetResult(task.Result{"key": "value"})

		assert.True(t, callbackCalled)
		assert.Equal(t, "value", callbackResult["key"])
	})
}

func TestTask_OnResult(t *testing.T) {
	t.Run("sets callback", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		called := false

		tsk.OnResult(func(_ task.Result) {
			called = true
		})

		tsk.SetResult(task.Result{})
		assert.True(t, called)
	})
}

func TestTask_ClearOnResult(t *testing.T) {
	t.Run("clears callback", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		called := false

		tsk.OnResult(func(_ task.Result) {
			called = true
		})

		tsk.ClearOnResult()
		tsk.SetResult(task.Result{})

		assert.False(t, called)
	})
}

func TestTask_GetMeta(t *testing.T) {
	t.Run("returns nil for unset metadata", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		meta := tsk.GetMeta()
		assert.Nil(t, meta)
	})
}

func TestTask_ReadError(t *testing.T) {
	t.Run("returns nil for task without error", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		err := tsk.ReadError()
		assert.Nil(t, err)
	})
}

func TestTask_Timeout(t *testing.T) {
	t.Run("GetTimeout returns zero time initially", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		timeout := tsk.GetTimeout()
		assert.True(t, timeout.IsZero())
	})

	t.Run("ClearTimeout sets timeout to zero", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		tsk.ClearTimeout()

		timeout := tsk.GetTimeout()
		assert.Equal(t, time.Unix(0, 0), timeout)
	})
}

func TestTask_ExeTime(t *testing.T) {
	t.Run("returns duration for finished task", func(t *testing.T) {
		startTime := time.Now().Add(-10 * time.Second)
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, startTime)

		exeTime := tsk.ExeTime()
		// Since FinishTime is zero, it uses time.Now()
		assert.GreaterOrEqual(t, exeTime, 10*time.Second)
	})
}

func TestTask_Manipulate(t *testing.T) {
	t.Run("runs function on metadata", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		called := false
		err := tsk.Manipulate(func(_ task.Metadata) error {
			called = true

			return nil
		})

		assert.NoError(t, err)
		assert.True(t, called)
	})
}

func TestTask_GetChildTaskPool(t *testing.T) {
	t.Run("returns nil initially", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		pool := tsk.GetChildTaskPool()
		assert.Nil(t, pool)
	})
}

func TestTask_GetTaskPool(t *testing.T) {
	t.Run("returns nil for unqueued task", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		pool := tsk.GetTaskPool()
		assert.Nil(t, pool)
	})
}

func TestTask_ConcurrentAccess(t *testing.T) {
	t.Run("handles concurrent reads", func(_ *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, nil, time.Now())

		var wg sync.WaitGroup

		for range 50 {
			wg.Go(func() {
				_ = tsk.ID()
				_ = tsk.JobName()
				_ = tsk.GetWorkerID()
				_ = tsk.QueueState()
				_, _ = tsk.Status()
				_ = tsk.GetResults()
				_ = tsk.GetTimeout()
			})
		}

		wg.Wait()
	})
}

// ==================== Pool Tests ====================

func TestPool_ID(t *testing.T) {
	t.Run("returns unique pool ID", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		iPool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		pool := wp.GetTaskPool(iPool.GetRootPool().ID())

		assert.NotEmpty(t, pool.ID())
	})

	t.Run("global pool has GlobalTaskPoolID", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool := wp.GetTaskPool(task.GlobalTaskPoolID)

		assert.Equal(t, task.GlobalTaskPoolID, pool.ID())
	})
}

func TestPool_IsRoot(t *testing.T) {
	t.Run("returns true for pool without parent", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.True(t, pool.IsRoot())
	})

	t.Run("global pool is root", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool := wp.GetTaskPool(task.GlobalTaskPoolID)

		assert.True(t, pool.IsRoot())
	})
}

func TestPool_IsGlobal(t *testing.T) {
	t.Run("returns true for global pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool := wp.GetTaskPool(task.GlobalTaskPoolID)

		assert.True(t, pool.IsGlobal())
	})

	t.Run("returns false for non-global pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.False(t, pool.IsGlobal())
	})
}

func TestPool_GetWorkerPool(t *testing.T) {
	t.Run("returns associated worker pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		result := pool.GetWorkerPool()
		assert.NotNil(t, result)
	})
}

func TestPool_TaskCount(t *testing.T) {
	t.Run("IncTaskCount increments total", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.Equal(t, 0, pool.GetTotalTaskCount())

		pool.IncTaskCount(5)
		assert.Equal(t, 5, pool.GetTotalTaskCount())

		pool.IncTaskCount(3)
		assert.Equal(t, 8, pool.GetTotalTaskCount())
	})

	t.Run("IncCompletedTasks increments completed count", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.Equal(t, 0, pool.GetCompletedTaskCount())

		pool.IncCompletedTasks(2)
		assert.Equal(t, 2, pool.GetCompletedTaskCount())

		pool.IncCompletedTasks(1)
		assert.Equal(t, 3, pool.GetCompletedTaskCount())
	})
}

func TestPool_Status(t *testing.T) {
	t.Run("returns status with zero values initially", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		status := pool.Status()
		assert.Equal(t, int64(0), status.Complete)
		assert.Equal(t, int64(0), status.Total)
		assert.Equal(t, int64(0), status.Failed)
		assert.Equal(t, float64(0), status.Progress)
	})

	t.Run("calculates progress correctly", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		pool.IncTaskCount(10)
		pool.IncCompletedTasks(5)

		status := pool.Status()
		assert.Equal(t, int64(5), status.Complete)
		assert.Equal(t, int64(10), status.Total)
		assert.Equal(t, float64(50), status.Progress)
	})

	t.Run("runtime increases over time", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		status1 := pool.Status()

		time.Sleep(10 * time.Millisecond)

		status2 := pool.Status()

		assert.Greater(t, status2.Runtime, status1.Runtime)
	})
}

func TestPool_GetRootPool(t *testing.T) {
	t.Run("returns self for root pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		root := pool.GetRootPool()
		assert.Equal(t, pool.ID(), root.ID())
	})
}

func TestPool_AddError(t *testing.T) {
	t.Run("adds task to error list", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskError, nil, time.Now())
		pool.AddError(tsk)

		errors := pool.Errors()
		assert.Len(t, errors, 1)
	})

	t.Run("can add multiple errors while they are read", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		tsk1 := task.NewTestTask("task-1", "TestJob", 0, task.TaskError, nil, time.Now())
		tsk2 := task.NewTestTask("task-2", "TestJob", 0, task.TaskError, nil, time.Now())

		var wg sync.WaitGroup

		wg.Go(func() { pool.AddError(tsk1) })
		wg.Go(func() { pool.AddError(tsk2) })

		_ = pool.Errors()

		wg.Wait()
		assert.Len(t, pool.Errors(), 2)
	})
}

func TestPool_Errors(t *testing.T) {
	t.Run("returns empty slice initially", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		errors := pool.Errors()
		assert.Empty(t, errors)
	})
}

func TestPool_CreatedInTask(t *testing.T) {
	t.Run("returns nil when not created in task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		creator := pool.CreatedInTask()
		assert.Nil(t, creator)
	})
}

func TestPool_LockUnlock(t *testing.T) {
	t.Run("LockExit and UnlockExit work without panic", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.NotPanics(t, func() {
			pool.LockExit()
			pool.UnlockExit()
		})
	})

	t.Run("multiple lock/unlock cycles work", func(_ *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		for range 10 {
			pool.LockExit()
			pool.UnlockExit()
		}
	})
}

func TestPool_AddCleanup(t *testing.T) {
	t.Run("registers cleanup function", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		called := false

		pool.AddCleanup(func(_ *task.Pool) {
			called = true
		})

		// Cleanup is not called immediately
		assert.False(t, called)
	})
}

func TestPool_HandleTaskExit(t *testing.T) {
	t.Run("returns true for non-replacement thread", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		canContinue := pool.HandleTaskExit()
		assert.True(t, canContinue)
	})
}

func TestPool_ConcurrentAccess(t *testing.T) {
	t.Run("handles concurrent task count operations", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup

		for range 100 {
			wg.Add(2)

			go func() {
				defer wg.Done()

				pool.IncTaskCount(1)
			}()

			go func() {
				defer wg.Done()

				_ = pool.GetTotalTaskCount()
			}()
		}

		wg.Wait()
		assert.Equal(t, 100, pool.GetTotalTaskCount())
	})

	t.Run("handles concurrent status reads", func(_ *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup

		for range 100 {
			wg.Go(func() {
				_ = pool.Status()
			})
		}

		wg.Wait()
	})
}

// ==================== WorkerPool Tests ====================

func TestNewWorkerPool(t *testing.T) {
	t.Run("creates worker pool with specified workers", func(t *testing.T) {
		wp := task.NewTestWorkerPool(4)

		assert.NotNil(t, wp)
	})

	t.Run("creates worker pool with at least 1 worker when 0 specified", func(t *testing.T) {
		wp := task.NewTestWorkerPool(0)

		assert.NotNil(t, wp)
	})

	t.Run("global pool is nil before Run is called", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		globalPool := wp.GetTaskPool(task.GlobalTaskPoolID)
		assert.Nil(t, globalPool)
	})

	t.Run("automatically creates global pool when Run is called", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		globalPool := wp.GetTaskPool(task.GlobalTaskPoolID)
		assert.NotNil(t, globalPool)
		assert.True(t, globalPool.IsGlobal())
	})
}

func TestWorkerPool_NewTaskPool(t *testing.T) {
	t.Run("creates new task pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.NotNil(t, pool)
		assert.NotEmpty(t, pool.ID())
	})

	t.Run("creates unique pool IDs", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool1, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		pool2, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		assert.NotEqual(t, pool1.ID(), pool2.ID())
	})

	t.Run("pool is retrievable by ID", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		retrieved := wp.GetTaskPool(pool.ID())
		assert.NotNil(t, retrieved)
		assert.Equal(t, pool.ID(), retrieved.ID())
	})
}

func TestWorkerPool_GetTaskPool(t *testing.T) {
	t.Run("returns nil for non-existent pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		pool := wp.GetTaskPool("non-existent-id")
		assert.Nil(t, pool)
	})

	t.Run("returns global pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		pool := wp.GetTaskPool(task.GlobalTaskPoolID)
		assert.NotNil(t, pool)
	})
}

func TestWorkerPool_RegisterJob(t *testing.T) {
	t.Run("registers job without panic", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		assert.NotPanics(t, func() {
			wp.RegisterJob("test-job", func(_ *task.Task) {})
		})
	})

	t.Run("registers job with options", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		assert.NotPanics(t, func() {
			wp.RegisterJob("test-job", func(_ *task.Task) {}, task.Options{Persistent: true, Unique: true})
		})
	})
}

func TestWorkerPool_DispatchJob(t *testing.T) {
	t.Run("returns error for non-registered job", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		meta := task.NewTestMetadata("non-existent-job")

		_, err := wp.DispatchJob(context.Background(), "non-existent-job", meta, nil)
		assert.Error(t, err)
	})

	t.Run("returns error for mismatched job name", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.RegisterJob("test-job", func(_ *task.Task) {})

		meta := task.NewTestMetadata("different-job")

		_, err := wp.DispatchJob(context.Background(), "test-job", meta, nil)
		assert.Error(t, err)
	})
}

func TestWorkerPool_GetTask(t *testing.T) {
	t.Run("returns nil for non-existent task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		tsk := wp.GetTask("non-existent-id")
		assert.Nil(t, tsk)
	})
}

func TestWorkerPool_GetTasks(t *testing.T) {
	t.Run("returns empty slice initially", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		tasks := wp.GetTasks()
		assert.Empty(t, tasks)
	})
}

func TestWorkerPool_GetTasksByJobName(t *testing.T) {
	t.Run("returns empty slice for non-existent job", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		tasks := wp.GetTasksByJobName("non-existent-job")
		assert.Empty(t, tasks)
	})
}

func TestWorkerPool_GetTaskPoolByJobName(t *testing.T) {
	t.Run("returns nil for non-existent job", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)

		pool := wp.GetTaskPoolByJobName("non-existent-job")
		assert.Nil(t, pool)
	})
}

func TestWorkerPool_ConcurrentAccess(t *testing.T) {
	t.Run("handles concurrent pool creation", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		var wg sync.WaitGroup

		pools := make(chan *task.Pool, 100)

		for range 100 {
			wg.Go(func() {
				pool, err := wp.NewTaskPool(false, nil)
				if err != nil {
					t.Fatal(err)
				}

				pools <- pool
			})
		}

		wg.Wait()
		close(pools)

		// All pools should be unique
		seen := make(map[string]bool)
		for pool := range pools {
			assert.False(t, seen[pool.ID()], "duplicate pool ID found")

			seen[pool.ID()] = true
		}
	})

	t.Run("handles concurrent job registration", func(_ *testing.T) {
		wp := task.NewTestWorkerPool(1)

		var wg sync.WaitGroup

		for i := range 100 {
			wg.Add(1)

			go func(idx int) {
				defer wg.Done()

				jobName := "test-job-" + string(rune('a'+idx%26))
				wp.RegisterJob(jobName, func(_ *task.Task) {})
			}(i)
		}

		wg.Wait()
	})
}

// ==================== Task Lifecycle Tests ====================

func TestTask_Cancel(t *testing.T) {
	t.Run("cancels running task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		started := make(chan struct{})
		canceled := make(chan struct{})

		wp.RegisterJob("cancelable-job", func(tsk *task.Task) {
			close(started)
			<-tsk.Ctx.Done()
			close(canceled)
		})

		meta := task.NewTestMetadata("cancelable-job")
		tsk, err := wp.DispatchJob(context.Background(), "cancelable-job", meta, nil)
		assert.NoError(t, err)

		<-started
		tsk.Cancel()

		select {
		case <-canceled:
			// Success - task was canceled
		case <-time.After(2 * time.Second):
			t.Error("task should have been canceled")
		}
	})
}

func TestTask_Success(t *testing.T) {
	t.Run("marks task as successful", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("success-job", func(tsk *task.Task) {
			tsk.Success("completed successfully")
		})

		meta := task.NewTestMetadata("success-job")
		tsk, err := wp.DispatchJob(context.Background(), "success-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})

	t.Run("marks task as successful without message", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("success-no-msg", func(tsk *task.Task) {
			tsk.Success()
		})

		meta := task.NewTestMetadata("success-no-msg")
		tsk, err := wp.DispatchJob(context.Background(), "success-no-msg", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})
}

func TestTask_Fail(t *testing.T) {
	t.Run("panics with ErrTaskError", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("fail-job", func(tsk *task.Task) {
			tsk.Fail(intentionalFailure)
		})

		meta := task.NewTestMetadata("fail-job")
		tsk, err := wp.DispatchJob(context.Background(), "fail-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskError, status)
	})
}

func TestTask_ReqNoErr(t *testing.T) {
	t.Run("does nothing for nil error", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("reqnoerr-nil", func(tsk *task.Task) {
			tsk.ReqNoErr(nil)
			tsk.Success()
		})

		meta := task.NewTestMetadata("reqnoerr-nil")
		tsk, err := wp.DispatchJob(context.Background(), "reqnoerr-nil", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})

	t.Run("fails for non-nil error", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		testErr := intentionalFailure

		wp.RegisterJob("reqnoerr-err", func(tsk *task.Task) {
			tsk.ReqNoErr(testErr)
		})

		meta := task.NewTestMetadata("reqnoerr-err")
		tsk, err := wp.DispatchJob(context.Background(), "reqnoerr-err", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskError, status)
	})
}

func TestTask_SetChildTaskPool(t *testing.T) {
	t.Run("sets child task pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		var childPool *task.Pool

		wp.RegisterJob("parent-job", func(tsk *task.Task) {
			var err error

			childPool, err = wp.NewTaskPool(false, tsk)
			if err != nil {
				tsk.Fail(err)

				return
			}

			tsk.SetChildTaskPool(childPool)
			tsk.Success()
		})

		meta := task.NewTestMetadata("parent-job")
		tsk, err := wp.DispatchJob(context.Background(), "parent-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		assert.NotNil(t, tsk.GetChildTaskPool())
	})
}

// ==================== Task Callback Tests ====================

func TestTask_SetPostAction(t *testing.T) {
	t.Run("runs after successful completion", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		postActionRan := make(chan bool, 1)

		wp.RegisterJob("post-action-job", func(tsk *task.Task) {
			tsk.SetResult(task.Result{"key": "value"})
			tsk.Success()
		})

		meta := task.NewTestMetadata("post-action-job")
		tsk, err := wp.DispatchJob(context.Background(), "post-action-job", meta, nil)
		assert.NoError(t, err)

		tsk.SetPostAction(func(_ task.Result) {
			postActionRan <- true
		})

		tsk.Wait()

		select {
		case ran := <-postActionRan:
			assert.True(t, ran)
		case <-time.After(2 * time.Second):
			t.Error("post action should have run")
		}
	})

	t.Run("runs immediately if task already completed successfully", func(t *testing.T) {
		tsk := task.NewTestTask("task-1", "TestJob", 0, task.TaskSuccess, task.Result{"key": "value"}, time.Now())

		postActionRan := false

		tsk.SetPostAction(func(_ task.Result) {
			postActionRan = true
		})

		assert.True(t, postActionRan)
	})
}

func TestTask_SetCleanup(t *testing.T) {
	t.Run("runs cleanup after task completes successfully", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		cleanupRan := make(chan bool, 1)

		wp.RegisterJob("cleanup-job", func(tsk *task.Task) {
			tsk.SetCleanup(func(_ *task.Task) {
				cleanupRan <- true
			})
			tsk.Success()
		})

		meta := task.NewTestMetadata("cleanup-job")
		tsk, err := wp.DispatchJob(context.Background(), "cleanup-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		select {
		case ran := <-cleanupRan:
			assert.True(t, ran)

			// The worker restores the task context after the cleanup returns.
			_ = tsk.Log()
		case <-time.After(2 * time.Second):
			t.Error("cleanup should have run")
		}
	})

	t.Run("runs cleanup after task fails", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		cleanupRan := make(chan bool, 1)

		wp.RegisterJob("cleanup-fail-job", func(tsk *task.Task) {
			// A cleanup that panics does not stop the ones after it.
			tsk.SetErrorCleanup(func(_ *task.Task) { panic("error cleanup") })
			tsk.SetCleanup(func(_ *task.Task) {
				cleanupRan <- true
			})
			tsk.Fail(intentionalFailure)
		})

		meta := task.NewTestMetadata("cleanup-fail-job")
		tsk, err := wp.DispatchJob(context.Background(), "cleanup-fail-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		select {
		case ran := <-cleanupRan:
			assert.True(t, ran)
		case <-time.After(2 * time.Second):
			t.Error("cleanup should have run")
		}
	})
}

func TestTask_SetErrorCleanup(t *testing.T) {
	t.Run("runs error cleanup when task fails", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		errorCleanupRan := make(chan bool, 1)

		wp.RegisterJob("error-cleanup-job", func(tsk *task.Task) {
			tsk.SetErrorCleanup(func(_ *task.Task) {
				errorCleanupRan <- true
			})
			tsk.Fail(intentionalFailure)
		})

		meta := task.NewTestMetadata("error-cleanup-job")
		tsk, err := wp.DispatchJob(context.Background(), "error-cleanup-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		select {
		case ran := <-errorCleanupRan:
			assert.True(t, ran)
		case <-time.After(2 * time.Second):
			t.Error("error cleanup should have run")
		}
	})

	t.Run("does not run error cleanup when task succeeds", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		errorCleanupRan := make(chan bool, 1)

		wp.RegisterJob("no-error-cleanup-job", func(tsk *task.Task) {
			tsk.SetErrorCleanup(func(_ *task.Task) {
				errorCleanupRan <- true
			})
			tsk.Success()
		})

		meta := task.NewTestMetadata("no-error-cleanup-job")
		tsk, err := wp.DispatchJob(context.Background(), "no-error-cleanup-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		select {
		case <-errorCleanupRan:
			t.Error("error cleanup should not have run for successful task")
		case <-time.After(500 * time.Millisecond):
			// Success - error cleanup did not run
		}
	})
}

// ==================== Task Timing Tests ====================

func TestTask_SetQueueState(t *testing.T) {
	t.Run("sets queue state", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("queue-state-job", func(tsk *task.Task) {
			tsk.SetQueueState(task.Sleeping)
			assert.Equal(t, task.Sleeping, tsk.QueueState())

			tsk.SetQueueState(task.Executing)
			assert.Equal(t, task.Executing, tsk.QueueState())

			tsk.Success()
		})

		meta := task.NewTestMetadata("queue-state-job")
		tsk, err := wp.DispatchJob(context.Background(), "queue-state-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()
	})
}

func TestTask_SetQueueTime(t *testing.T) {
	t.Run("sets queue time", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		testTime := time.Now().Add(-1 * time.Hour)

		wp.RegisterJob("queue-time-job", func(tsk *task.Task) {
			tsk.QueueTime.Set(testTime)
			tsk.Success()
		})

		meta := task.NewTestMetadata("queue-time-job")
		tsk, err := wp.DispatchJob(context.Background(), "queue-time-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()
	})
}

func TestTask_QueueTimeDuration(t *testing.T) {
	t.Run("returns duration in queue", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		var duration time.Duration

		wp.RegisterJob("queue-duration-job", func(tsk *task.Task) {
			duration = tsk.QueueTimeDuration()
			tsk.Success()
		})

		meta := task.NewTestMetadata("queue-duration-job")
		tsk, err := wp.DispatchJob(context.Background(), "queue-duration-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		assert.GreaterOrEqual(t, duration, time.Duration(0))
	})
}

func TestTask_SetTimeout(t *testing.T) {
	t.Run("sets timeout and triggers cancelation", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("timeout-job", func(tsk *task.Task) {
			tsk.SetTimeout(time.Now().Add(100 * time.Millisecond))

			// Wait for timeout
			<-tsk.Ctx.Done()
		})

		meta := task.NewTestMetadata("timeout-job")
		tsk, err := wp.DispatchJob(context.Background(), "timeout-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskCanceled, status)
		assert.ErrorIs(t, tsk.ReadError(), task.ErrTaskTimeout)
	})
}

func TestTask_ExeTime_Running(t *testing.T) {
	t.Run("returns time since start for running task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		var exeTime time.Duration

		wp.RegisterJob("exetime-job", func(tsk *task.Task) {
			time.Sleep(50 * time.Millisecond)

			exeTime = tsk.ExeTime()
			tsk.Success()
		})

		meta := task.NewTestMetadata("exetime-job")
		tsk, err := wp.DispatchJob(context.Background(), "exetime-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		assert.GreaterOrEqual(t, exeTime, 50*time.Millisecond)
	})
}

func TestTask_ReadError_WithError(t *testing.T) {
	t.Run("returns error for failed task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("read-error-job", func(tsk *task.Task) {
			tsk.Fail(intentionalFailure)
		})

		meta := task.NewTestMetadata("read-error-job")
		tsk, err := wp.DispatchJob(context.Background(), "read-error-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		taskErr := tsk.ReadError()
		assert.NotNil(t, taskErr)
	})
}

// ==================== Pool Workflow Tests ====================

func TestPool_QueueTask(t *testing.T) {
	t.Run("queues and executes task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		executed := make(chan bool, 1)

		wp.RegisterJob("queue-task-job", func(tsk *task.Task) {
			executed <- true

			tsk.Success()
		})

		meta := task.NewTestMetadata("queue-task-job")
		tsk, err := wp.DispatchJob(context.Background(), "queue-task-job", meta, nil)
		assert.NoError(t, err)

		select {
		case <-executed:
			// Success
		case <-time.After(2 * time.Second):
			t.Error("task should have been executed")
		}

		tsk.Wait()
	})
}

func TestPool_Cancel(t *testing.T) {
	t.Run("cancels all tasks in pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		started := make(chan struct{})
		finished := make(chan struct{})

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		wp.RegisterJob("cancel-pool-job", func(tsk *task.Task) {
			close(started)
			<-tsk.Ctx.Done()

			// A job that wakes up and finishes after the cancel does not change its status.
			tsk.SetQueueState(task.Executing)
			tsk.Success()
			close(finished)
		})

		meta := task.NewTestMetadata("cancel-pool-job")
		tsk, err := wp.DispatchJob(context.Background(), "cancel-pool-job", meta, pool)
		assert.NoError(t, err)

		<-started
		pool.Cancel()

		<-finished

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskCanceled, status)
		assert.ErrorIs(t, tsk.ReadError(), task.ErrTaskCanceled)
	})
}

func TestPool_SignalAllQueued(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("closes a pool whose tasks have all ended, canceled: %v", canceled), func(t *testing.T) {
			wp := task.NewTestWorkerPool(2)
			wp.Run(task.NewTestContext())

			pool, err := wp.NewTaskPool(true, nil)
			if err != nil {
				t.Fatal(err)
			}

			wp.RegisterJob("signal-job", func(tsk *task.Task) {
				tsk.Success()
			})

			meta := task.NewTestMetadata("signal-job")
			_, err = wp.DispatchJob(context.Background(), "signal-job", meta, pool)
			assert.NoError(t, err)

			require.Eventually(t, func() bool { return pool.GetCompletedTaskCount() == 1 }, 2*time.Second, time.Millisecond)

			if canceled {
				pool.Cancel()
			}

			pool.SignalAllQueued()

			assert.Nil(t, wp.GetTaskPool(pool.ID()))
		})
	}
}

func TestPool_RemoveTask(t *testing.T) {
	t.Run("removes task from pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		wp.RegisterJob("remove-task-job", func(tsk *task.Task) {
			tsk.Success()
		})

		meta := task.NewTestMetadata("remove-task-job")
		tsk, err := wp.DispatchJob(context.Background(), "remove-task-job", meta, pool)
		assert.NoError(t, err)

		tsk.Wait()

		pool.RemoveTask(tsk.ID())
	})
}

func TestWorkerPool_RetainsFinishedTask(t *testing.T) {
	wp := task.NewTestWorkerPool(2)
	wp.Run(task.NewTestContext())

	settled := make(chan struct{})

	wp.RegisterJob("retain-finished-job", func(tsk *task.Task) {
		tsk.SetPostAction(func(task.Result) { close(settled) })
		tsk.Success()
	})

	meta := task.NewTestMetadata("retain-finished-job")
	tsk, err := wp.DispatchJob(context.Background(), "retain-finished-job", meta, nil)
	require.NoError(t, err)

	tsk.Wait()
	<-settled // wait for the post-action so the pool's task map has settled

	assert.Same(t, tsk, wp.GetTask(tsk.ID()), "a finished non-persistent task should remain queryable in the worker pool")
}

func TestTask_ExitStampsFinishTime(t *testing.T) {
	for name, end := range map[string]func(*task.Task){
		"cancel":  func(tsk *task.Task) { tsk.Cancel() },
		"success": func(tsk *task.Task) { tsk.Success() },
	} {
		t.Run(name, func(t *testing.T) {
			tsk := task.NewTestQueueableTask("finish-time-task", "TestJob")
			require.True(t, tsk.GetFinishTime().IsZero(), "a fresh task should have no finish time")

			end(tsk)

			assert.False(t, tsk.GetFinishTime().IsZero(), "ending a task should stamp its finish time")
		})
	}
}

func TestPool_Wait(t *testing.T) {
	t.Run("waits for all tasks to complete", func(t *testing.T) {
		wp := task.NewTestWorkerPool(4)
		wp.Run(task.NewTestContext())

		completedCount := 0

		var mu sync.Mutex

		var pool *task.Pool

		wp.RegisterJob("wait-job", func(tsk *task.Task) {
			time.Sleep(50 * time.Millisecond)
			mu.Lock()

			completedCount++
			wlog.GlobalLogger().Info().Msgf("Completed tasks: %d", completedCount)

			mu.Unlock()
			tsk.Success()
		}, task.Options{Unique: true})

		wp.RegisterJob("wait-parent-job", func(parentTsk *task.Task) {
			var err error

			// Create pool inside task so createdBy is set
			pool, err = wp.NewTaskPool(false, parentTsk)
			if err != nil {
				parentTsk.Fail(err)

				return
			}

			for range 3 {
				meta := task.NewTestMetadata("wait-job")

				_, err := wp.DispatchJob(context.Background(), "wait-job", meta, pool)
				if err != nil {
					parentTsk.Fail(err)

					return
				}
			}

			pool.SignalAllQueued()
			pool.Wait(false, parentTsk)

			mu.Lock()

			count := completedCount

			mu.Unlock()

			if count != 3 {
				parentTsk.Fail(wlerrors.Errorf("expected 3 completed tasks, got %d", count))

				return
			}

			parentTsk.Success()
		})

		meta := task.NewTestMetadata("wait-parent-job")
		parentTsk, err := wp.DispatchJob(context.Background(), "wait-parent-job", meta, nil)
		assert.NoError(t, err)

		parentTsk.Wait()

		done, status := parentTsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})

	t.Run("returns immediately for global pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		globalPool := wp.GetTaskPool(task.GlobalTaskPoolID)

		// Should not block
		done := make(chan bool)

		go func() {
			globalPool.Wait(false)

			done <- true
		}()

		select {
		case <-done:
			// Success - returned immediately
		case <-time.After(1 * time.Second):
			t.Error("Wait should return immediately for global pool")
		}
	})
}

// ==================== WorkerPool Execution Tests ====================

func TestWorkerPool_Run(t *testing.T) {
	t.Run("starts workers and processes tasks", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		executed := make(chan bool, 1)

		wp.RegisterJob("run-test-job", func(tsk *task.Task) {
			executed <- true

			tsk.Success()
		})

		meta := task.NewTestMetadata("run-test-job")
		tsk, err := wp.DispatchJob(context.Background(), "run-test-job", meta, nil)
		assert.NoError(t, err)

		select {
		case <-executed:
			// Success
		case <-time.After(2 * time.Second):
			t.Error("task should have been executed")
		}

		tsk.Wait()
	})
}

func TestWorkerPool_DispatchJob_FullFlow(t *testing.T) {
	t.Run("dispatches and completes job successfully", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("full-flow-job", func(tsk *task.Task) {
			tsk.SetResult(task.Result{"processed": true})
			tsk.Success()
		})

		meta := task.NewTestMetadata("full-flow-job")
		tsk, err := wp.DispatchJob(context.Background(), "full-flow-job", meta, nil)
		assert.NoError(t, err)
		assert.NotNil(t, tsk)

		tsk.Wait()

		result := tsk.GetResult()
		assert.Equal(t, true, result["processed"])

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)

		rerun, err := wp.DispatchJob(context.Background(), "full-flow-job", meta, nil)
		assert.NoError(t, err)
		assert.NotSame(t, tsk, rerun, "a finished task should not block a new dispatch")
	})

	t.Run("dispatches job to specific pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		wp.RegisterJob("pool-specific-job", func(tsk *task.Task) {
			tsk.Success()
		})

		meta := task.NewTestMetadata("pool-specific-job")
		tsk, err := wp.DispatchJob(context.Background(), "pool-specific-job", meta, pool)
		assert.NoError(t, err)

		pool.SignalAllQueued()
		tsk.Wait()

		done, _ := tsk.Status()
		assert.True(t, done)
	})

	t.Run("concurrent dispatches of the same job return one task", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		canFinish := make(chan struct{})
		defer close(canFinish)

		// Unique is set explicitly because only jobs without it are deduplicated.
		wp.RegisterJob("dup-job", func(_ *task.Task) { <-canFinish }, task.Options{Unique: false})

		for range 100 {
			meta := newUniqueMeta("dup-job")
			tasks := make([]*task.Task, 16)

			var wg sync.WaitGroup

			for i := range tasks {
				wg.Go(func() {
					var err error

					tasks[i], err = wp.DispatchJob(context.Background(), "dup-job", meta, nil)
					assert.NoError(t, err)
				})
			}

			wg.Wait()

			for _, tsk := range tasks {
				require.Same(t, tasks[0], tsk)
			}
		}
	})
}

func TestWorkerPool_AddHit(t *testing.T) {
	t.Run("schedules timeout hit", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("hit-job", func(tsk *task.Task) {
			wp.AddHit(time.Now().Add(100*time.Millisecond), tsk)
			<-tsk.Ctx.Done()
		})

		meta := task.NewTestMetadata("hit-job")
		tsk, err := wp.DispatchJob(context.Background(), "hit-job", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()
	})
}

func TestWorkerPool_GetTasksByJobName_WithTasks(t *testing.T) {
	t.Run("returns every task with the job name", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		canFinish := make(chan struct{})

		wp.RegisterJob("named-job", func(tsk *task.Task) {
			<-canFinish
			tsk.Success()
		})

		for range 2 {
			_, err := wp.DispatchJob(context.Background(), "named-job", newUniqueMeta("named-job"), nil)
			assert.NoError(t, err)
		}

		assert.Len(t, wp.GetTasksByJobName("named-job"), 2)

		close(canFinish)
	})
}

func TestWorkerPool_NewTaskPool_WithCreatedBy(t *testing.T) {
	t.Run("creates pool with parent task reference", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		var childPool *task.Pool

		wp.RegisterJob("parent-task", func(tsk *task.Task) {
			var err error

			childPool, err = wp.NewTaskPool(false, tsk)
			if err != nil {
				tsk.Fail(err)

				return
			}

			tsk.Success()
		})

		meta := task.NewTestMetadata("parent-task")
		tsk, err := wp.DispatchJob(context.Background(), "parent-task", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		assert.NotNil(t, childPool)
		assert.NotNil(t, childPool.CreatedInTask())
	})

	t.Run("creates pool with replacement worker", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		var childPool *task.Pool

		wp.RegisterJob("replacement-parent", func(tsk *task.Task) {
			var err error

			childPool, err = wp.NewTaskPool(true, tsk)
			if err != nil {
				tsk.Fail(err)

				return
			}

			childPool.SignalAllQueued()
			tsk.Success()
		})

		meta := task.NewTestMetadata("replacement-parent")
		tsk, err := wp.DispatchJob(context.Background(), "replacement-parent", meta, nil)
		assert.NoError(t, err)

		tsk.Wait()

		assert.NotNil(t, childPool)
	})
}

func TestWorkerPool_GetTaskPoolByJobName_WithMatch(t *testing.T) {
	t.Run("returns pool created by matching job", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		started := make(chan struct{})
		canFinish := make(chan struct{})

		wp.RegisterJob("pool-creator-job", func(tsk *task.Task) {
			_, err := wp.NewTaskPool(false, tsk)
			if err != nil {
				tsk.Fail(err)

				return
			}

			close(started)
			<-canFinish
			tsk.Success()
		})

		meta := task.NewTestMetadata("pool-creator-job")
		_, err := wp.DispatchJob(context.Background(), "pool-creator-job", meta, nil)
		assert.NoError(t, err)

		<-started

		pool := wp.GetTaskPoolByJobName("pool-creator-job")
		assert.NotNil(t, pool)

		close(canFinish)
	})
}

// ==================== Task Q Method Tests ====================

func TestTask_Q_WithPool(t *testing.T) {
	t.Run("queues task to pool", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		pool, err := wp.NewTaskPool(false, nil)
		if err != nil {
			t.Fatal(err)
		}

		executed := make(chan bool, 1)

		wp.RegisterJob("q-job", func(tsk *task.Task) {
			executed <- true

			tsk.Success()
		})

		meta := task.NewTestMetadata("q-job")
		tsk, err := wp.DispatchJob(context.Background(), "q-job", meta, pool)
		assert.NoError(t, err)

		pool.SignalAllQueued()

		select {
		case <-executed:
			// Success
		case <-time.After(2 * time.Second):
			t.Error("task should have been executed")
		}

		tsk.Wait()
	})
}

// ==================== Task ClearAndRecompute Tests ====================
// Note: ClearAndRecompute is tested implicitly via the task lifecycle.
// Full testing requires fixing race conditions in production code.

// ==================== Pool GetRootPool Tests ====================

func TestPool_GetRootPool_NestedPools(t *testing.T) {
	t.Run("nested pools complete with a single worker", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		waitForThree := func(jobName string) task.HandlerFunc {
			return func(tsk *task.Task) {
				pool, err := wp.NewTaskPool(true, tsk)
				tsk.ReqNoErr(err)

				for range 3 {
					_, err = wp.DispatchJob(context.Background(), jobName, newUniqueMeta(jobName), pool)
					tsk.ReqNoErr(err)
				}

				pool.SignalAllQueued()
				pool.Wait(true, tsk)
			}
		}

		wp.RegisterJob("root-pool-job", waitForThree("child-pool-job"))
		wp.RegisterJob("child-pool-job", waitForThree("failing-job"))

		var running atomic.Int64

		wp.RegisterJob("failing-job", func(tsk *task.Task) {
			assert.EqualValues(t, 1, running.Add(1))
			time.Sleep(time.Millisecond)
			running.Add(-1)

			tsk.Fail(intentionalFailure)
		})

		for range 20 {
			tsk, err := wp.DispatchJob(context.Background(), "root-pool-job", newUniqueMeta("root-pool-job"), nil)
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				done, _ := tsk.Status()

				return done
			}, 2*time.Second, time.Millisecond)

			childPool := tsk.GetChildTaskPool()
			assert.Equal(t, childPool.GetTotalTaskCount(), childPool.GetCompletedTaskCount())
			assert.Len(t, childPool.Errors(), 9)

			for _, childTsk := range childPool.GetTasks() {
				grandchildPool := childTsk.GetChildTaskPool()
				assert.Equal(t, childPool.ID(), grandchildPool.GetRootPool().ID())
				assert.Len(t, grandchildPool.Errors(), 3)
			}
		}
	})
}

// ==================== Scheduler Concurrency Tests ====================

func TestWorkerPool_ConcurrentDispatchQueueRace(t *testing.T) {
	t.Run("concurrent dispatch races scheduler drain on taskQueue", func(t *testing.T) {
		wp := task.NewTestWorkerPool(4)
		wp.Run(task.NewTestContext())

		wp.RegisterJob("race-job", func(_ *task.Task) {})

		var wg sync.WaitGroup

		for range 8 {
			wg.Go(func() {
				for range 200 {
					meta := newUniqueMeta("race-job")

					_, err := wp.DispatchJob(context.Background(), "race-job", meta, nil)
					assert.NoError(t, err)
				}
			})
		}

		wg.Wait()
	})
}

func TestWorkerPool_SchedulerCanceledTaskUnlock(t *testing.T) {
	t.Run("scheduler does not panic when last queued task is canceled", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		release := make(chan struct{})

		// A blocking handler keeps the single worker busy so dispatched tasks
		// pile up in the queue, letting the scheduler pop tasks whose context
		// has already been canceled.
		wp.RegisterJob("blocker-job", func(tsk *task.Task) {
			select {
			case <-release:
			case <-tsk.Ctx.Done():
			}
		})

		// Saturate the worker and the taskStream buffer.
		for range 4 {
			meta := newUniqueMeta("blocker-job")
			_, err := wp.DispatchJob(context.Background(), "blocker-job", meta, nil)
			assert.NoError(t, err)
		}

		// Repeatedly dispatch a task and cancel it immediately so the scheduler
		// hits the canceled branch in taskScheduler.
		for range 2000 {
			meta := newUniqueMeta("blocker-job")

			tsk, err := wp.DispatchJob(context.Background(), "blocker-job", meta, nil)
			assert.NoError(t, err)

			tsk.Cancel()
		}

		// Give the scheduler time to drain (and panic if the bug is present).
		time.Sleep(200 * time.Millisecond)

		close(release)
	})
}

func TestWorkerPool_PriorityScheduling(t *testing.T) {
	t.Run("higher priority tasks execute before lower priority tasks", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		gateStarted := make(chan struct{})
		release := make(chan struct{})

		var orderMu sync.Mutex

		var order []string

		record := func(tsk *task.Task) {
			orderMu.Lock()
			defer orderMu.Unlock()

			order = append(order, tsk.ID())
		}

		wp.RegisterJob("gate-job", func(_ *task.Task) {
			close(gateStarted)
			<-release
		})
		wp.RegisterJob("filler-job", record, task.Options{Priority: 1})
		wp.RegisterJob("low-job", record, task.Options{Priority: 1})
		wp.RegisterJob("high-job", record, task.Options{Priority: 2})

		// Occupy the single worker so subsequent tasks accumulate in the queue.
		gate, err := wp.DispatchJob(context.Background(), "gate-job", newUniqueMeta("gate-job"), nil)
		assert.NoError(t, err)

		<-gateStarted

		// Fill the taskStream buffer (2 slots) and the scheduler's in-hand slot,
		// so everything dispatched below stays in the priority queue until release.
		fillers := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "filler-job", newUniqueMeta("filler-job"), nil)
			assert.NoError(t, err)

			fillers = append(fillers, tsk)
		}

		lows := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "low-job", newUniqueMeta("low-job"), nil)
			assert.NoError(t, err)

			lows = append(lows, tsk)
		}

		highs := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "high-job", newUniqueMeta("high-job"), nil)
			assert.NoError(t, err)

			highs = append(highs, tsk)
		}

		close(release)

		gate.Wait()

		for _, tsk := range slices.Concat(fillers, lows, highs) {
			tsk.Wait()
		}

		// Every high-priority task must execute before every low-priority task.
		for _, h := range highs {
			for _, l := range lows {
				assert.Less(t, slices.Index(order, h.ID()), slices.Index(order, l.ID()))
			}
		}

		// Equal-priority tasks keep FIFO order.
		for i := range len(highs) - 1 {
			assert.Less(t, slices.Index(order, highs[i].ID()), slices.Index(order, highs[i+1].ID()))
		}

		for i := range len(lows) - 1 {
			assert.Less(t, slices.Index(order, lows[i].ID()), slices.Index(order, lows[i+1].ID()))
		}
	})

	t.Run("jobs registered without a priority schedule ahead of background scan priorities", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		gateStarted := make(chan struct{})
		release := make(chan struct{})

		var orderMu sync.Mutex

		var order []string

		record := func(tsk *task.Task) {
			orderMu.Lock()
			defer orderMu.Unlock()

			order = append(order, tsk.ID())
		}

		wp.RegisterJob("gate-job", func(_ *task.Task) {
			close(gateStarted)
			<-release
		})
		// Fillers run at PriorityHigh so they are always the three tasks committed to
		// the taskStream buffer and the scheduler's in-hand slot, even when the
		// scheduler drains the queue slower than the dispatch loop below runs.
		wp.RegisterJob("filler-job", record, task.Options{Priority: task.PriorityXHigh})
		wp.RegisterJob("background-job", record, task.Options{Priority: task.PriorityBackground})
		wp.RegisterJob("default-job", record)
		wp.RegisterJob("high-job", record, task.Options{Priority: task.PriorityXHigh})

		// Occupy the single worker so subsequent tasks accumulate in the queue.
		gate, err := wp.DispatchJob(context.Background(), "gate-job", newUniqueMeta("gate-job"), nil)
		assert.NoError(t, err)

		<-gateStarted

		// Fill the taskStream buffer (2 slots) and the scheduler's in-hand slot,
		// so everything dispatched below stays in the priority queue until release.
		fillers := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "filler-job", newUniqueMeta("filler-job"), nil)
			assert.NoError(t, err)

			fillers = append(fillers, tsk)
		}

		backgrounds := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "background-job", newUniqueMeta("background-job"), nil)
			assert.NoError(t, err)

			backgrounds = append(backgrounds, tsk)
		}

		defaults := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "default-job", newUniqueMeta("default-job"), nil)
			assert.NoError(t, err)

			defaults = append(defaults, tsk)
		}

		highs := make([]*task.Task, 0, 3)

		for range 3 {
			tsk, err := wp.DispatchJob(context.Background(), "high-job", newUniqueMeta("high-job"), nil)
			assert.NoError(t, err)

			highs = append(highs, tsk)
		}

		close(release)

		gate.Wait()

		for _, tsk := range slices.Concat(fillers, backgrounds, defaults, highs) {
			tsk.Wait()
		}

		// High-priority tasks execute before default-priority tasks.
		for _, h := range highs {
			for _, d := range defaults {
				assert.Less(t, slices.Index(order, h.ID()), slices.Index(order, d.ID()))
			}
		}

		// Default-priority tasks execute before background scan-priority tasks,
		// even though the background tasks were dispatched first.
		for _, d := range defaults {
			for _, b := range backgrounds {
				assert.Less(t, slices.Index(order, d.ID()), slices.Index(order, b.ID()))
			}
		}
	})
}

func TestWorkerPool_SchedulerShutdown(t *testing.T) {
	t.Run("scheduler exits when canceled while blocked sending to task stream", func(t *testing.T) {
		ctx, cancel := task.NewTestContextWithCancel()

		wp := task.NewTestWorkerPool(1)
		wp.Run(ctx)

		started := make(chan struct{}, 4)
		release := make(chan struct{})

		wp.RegisterJob("blocking-job", func(_ *task.Task) {
			started <- struct{}{}

			<-release
		})

		// Occupy the single worker.
		_, err := wp.DispatchJob(context.Background(), "blocking-job", newUniqueMeta("blocking-job"), nil)
		assert.NoError(t, err)

		<-started

		// Fill the taskStream buffer (2 slots) plus one more so the scheduler
		// blocks sending to the full stream.
		for range 3 {
			_, err := wp.DispatchJob(context.Background(), "blocking-job", newUniqueMeta("blocking-job"), nil)
			assert.NoError(t, err)
		}

		// Give the scheduler time to reach the blocked send.
		time.Sleep(100 * time.Millisecond)

		cancel()

		// Let the in-flight task finish; the worker then exits without draining
		// the stream because the pool context is canceled.
		close(release)

		wg, ok := ctx.Value(context_mod.WgKey).(*sync.WaitGroup)
		assert.True(t, ok)

		done := make(chan struct{})

		go func() {
			wg.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("worker pool did not shut down cleanly; scheduler is likely blocked sending to the task stream")
		}
	})

	t.Run("shutdown right after start waits for every worker", func(_ *testing.T) {
		for range 100 {
			ctx, cancel := task.NewTestContextWithCancel()

			task.NewTestWorkerPool(4).Run(ctx)
			cancel()

			ctx.Value(context_mod.WgKey).(*sync.WaitGroup).Wait()
		}
	})
}

// ==================== Pool IsRoot Additional Tests ====================

func TestPool_IsRoot_NilCheck(t *testing.T) {
	t.Run("returns false for nil pool", func(t *testing.T) {
		var pool *task.Pool
		assert.False(t, pool.IsRoot())
	})
}

// ==================== Queue Cancellation Accounting Tests ====================

func TestPool_QueuedTaskCancelCompletesPool(t *testing.T) {
	t.Run("task canceled while queued still closes waitChan and lets its pool complete", func(t *testing.T) {
		wp := task.NewTestWorkerPool(2)
		wp.Run(task.NewTestContext())

		release := make(chan struct{})

		wp.RegisterJob("occupant-child-job", func(tsk *task.Task) {
			<-release
			tsk.Success()
		})

		wp.RegisterJob("canceled-child-job", func(tsk *task.Task) {
			// Should not run; it is canceled before ever being scheduled.
			tsk.Success()
		})

		var canceledTask *task.Task

		wp.RegisterJob("parent-job", func(parentTsk *task.Task) {
			pool, err := wp.NewTaskPool(false, parentTsk)
			if err != nil {
				parentTsk.Fail(err)

				return
			}

			// Occupy the second worker so the next dispatched task has to queue.
			_, err = wp.DispatchJob(context.Background(), "occupant-child-job", newUniqueMeta("occupant-child-job"), pool)
			if err != nil {
				parentTsk.Fail(err)

				return
			}

			canceledTask, err = wp.DispatchJob(context.Background(), "canceled-child-job", newUniqueMeta("canceled-child-job"), pool)
			if err != nil {
				parentTsk.Fail(err)

				return
			}

			canceledTask.Cancel()

			// A canceled task has an exit status before its context is done.
			endedTask, err := wp.DispatchJob(context.Background(), "canceled-child-job", newUniqueMeta("canceled-child-job"), pool)
			if err != nil {
				parentTsk.Fail(err)

				return
			}

			endedTask.Success()

			pool.SignalAllQueued()

			close(release)

			pool.Wait(false, parentTsk)

			parentTsk.Success()
		})

		meta := task.NewTestMetadata("parent-job")
		parentTsk, err := wp.DispatchJob(context.Background(), "parent-job", meta, nil)
		require.NoError(t, err)

		waitDone := make(chan struct{})

		go func() {
			parentTsk.Wait()
			close(waitDone)
		}()

		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			t.Fatal("pool.Wait() never returned; a queued-canceled task likely left its pool short of complete")
		}

		done, status := parentTsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)

		canceledWaitDone := make(chan struct{})

		go func() {
			canceledTask.Wait()
			close(canceledWaitDone)
		}()

		select {
		case <-canceledWaitDone:
		case <-time.After(2 * time.Second):
			t.Fatal("canceled task's Wait() never returned; its waitChan was not closed")
		}
	})
}

// ==================== Worker Pool Shutdown / Global Dispatch Tests ====================

func TestWorkerPool_DispatchJob_RejectsAfterShutdown(t *testing.T) {
	t.Run("rejects dispatch synchronously once the worker pool context is already canceled", func(t *testing.T) {
		ctx, cancel := task.NewTestContextWithCancel()

		wp := task.NewTestWorkerPool(1)
		wp.Run(ctx)

		wp.RegisterJob("shutdown-reject-job", func(tsk *task.Task) {
			tsk.Success()
		})

		cancel()

		_, err := wp.DispatchJob(context.Background(), "shutdown-reject-job", task.NewTestMetadata("shutdown-reject-job"), nil)
		assert.Error(t, err)
	})
}

func TestWorkerPool_DispatchJob_GlobalPoolSurvivesCallerCancel(t *testing.T) {
	t.Run("global pool task keeps running after the dispatching caller's context is canceled", func(t *testing.T) {
		wp := task.NewTestWorkerPool(1)
		wp.Run(task.NewTestContext())

		started := make(chan struct{})
		finish := make(chan struct{})

		wp.RegisterJob("global-survive-job", func(tsk *task.Task) {
			close(started)

			select {
			case <-tsk.Ctx.Done():
				tsk.Fail(wlerrors.New("task context was canceled by the dispatching caller's context"))
			case <-finish:
				tsk.Success()
			}
		})

		callerCtx, callerCancel := context.WithCancel(context.Background())

		meta := task.NewTestMetadata("global-survive-job")
		tsk, err := wp.DispatchJob(callerCtx, "global-survive-job", meta, nil)
		require.NoError(t, err)

		<-started
		callerCancel()

		// Give any (incorrect) cancellation propagation a chance to land before proceeding.
		time.Sleep(50 * time.Millisecond)

		close(finish)

		tsk.Wait()

		done, status := tsk.Status()
		assert.True(t, done)
		assert.Equal(t, task.TaskSuccess, status)
	})
}
