import { defineStore } from 'pinia'
import { Task, type TaskType, type TaskParams } from '~/types/task'
import { WsSubscriptionType } from '~/types/websocket'
import { useReconnectListener } from '~/composables/useReconnectListener'
import useLocationStore from './location'

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type TaskPromiseParams<T = any> = {
    resolve: (ti: T) => void
    reject: (reason: Error) => void
    taskID: string
}

export const useTasksStore = defineStore('tasks', () => {
    const tasks = shallowRef<Map<string, Task<TaskType>>>()
    const taskPromises = shallowRef<Map<string, TaskPromiseParams>>(new Map())

    const anyRunning = computed(() => {
        if (!tasks.value) return false

        return Array.from(tasks.value.values()).some((task) => task.isRunning)
    })

    function setTaskPromise<T>(params: TaskPromiseParams<T>) {
        taskPromises.value.set(params.taskID, params)
    }

    function removeTaskPromise(taskID: string) {
        taskPromises.value.delete(taskID)
    }

    function upsertTask(taskID: string, params: TaskParams) {
        if (!tasks.value) {
            tasks.value = new Map()
        }

        let task: Task
        if (!tasks.value.has(taskID)) {
            task = new Task(params)
            tasks.value.set(taskID, task)
            useReconnectListener().addSub(taskID, WsSubscriptionType.Task, useLocationStore().activeShareID)
        } else {
            task = tasks.value.get(taskID)!
            task.updateProgress(params)
        }

        // Trigger reactivity
        triggerRef(tasks)
    }

    // Stops listening for the task, and passes its promise to settle, if there is one.
    function endTask(taskID: string, settle: (promise: TaskPromiseParams) => void) {
        useReconnectListener().removeSub(taskID)

        const taskProm = taskPromises.value.get(taskID)
        if (taskProm) {
            settle(taskProm)
            removeTaskPromise(taskID)
        }
    }

    function setTaskComplete<T>(taskID: string, content: T) {
        if (tasks.value && tasks.value.has(taskID)) {
            const task = tasks.value.get(taskID)!
            task.setComplete()

            // Trigger reactivity
            triggerRef(tasks)
        }

        endTask(taskID, (promise) => promise.resolve(content))
    }

    function cancelTask(taskID: string) {
        endTask(taskID, (promise) => promise.reject(new Error('Task canceled')))

        if (!tasks.value || !tasks.value.has(taskID)) return

        const task = tasks.value.get(taskID)!
        task.setCanceled()

        // Trigger reactivity
        triggerRef(tasks)
    }

    function failTask(taskID: string, opts?: { tasksFailed?: number }) {
        endTask(taskID, (promise) => promise.reject(new Error('Task failed')))

        if (!tasks.value || !tasks.value.has(taskID)) {
            console.warn('Tried to fail a task that does not exist:', taskID)
            return
        }

        const task = tasks.value.get(taskID)!
        task.setFailed(opts)

        // Trigger reactivity
        triggerRef(tasks)
    }

    function removeTask(taskID: string) {
        if (!tasks.value) return

        tasks.value.delete(taskID)

        // Trigger reactivity
        triggerRef(tasks)
    }

    return {
        tasks,
        anyRunning,
        taskPromises,

        upsertTask,
        setTaskComplete,
        removeTask,
        cancelTask,
        failTask,

        setTaskPromise,
        removeTaskPromise,
    }
})
