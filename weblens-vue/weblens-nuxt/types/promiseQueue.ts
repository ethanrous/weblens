export type Task<R = void, A = R> = (args: A) => Promise<R>

export default class TaskQueue {
    // The waiting tasks of each group, with the group that has waited longest first.
    private groups: Map<string, Task[]> = new Map()
    private activeRunnerCount: number = 0

    constructor(private maxConcurrentRunners: number) {}

    private async runWithNextRunner<T>({
        getNext,
        onFailure,
        initCtx,
    }: {
        getNext: (ctx: T) => Task<T, void> | undefined
        onFailure?: (err: Error) => void
        initCtx: T
    }) {
        let ctx: T = initCtx
        while (true) {
            const task = getNext(ctx)
            if (!task) {
                break // Exit if no more tasks are available
            }

            try {
                ctx = await task()
            } catch (err) {
                console.error('Task failed:', err)
                onFailure?.(err as Error)
                break // Exit on error
            }
        }
    }

    // A runner stays with its group while tasks of it wait, so a group that has started always has a runner.
    private async run() {
        this.activeRunnerCount++

        let groupID: string | undefined
        while (this.groups.size !== 0) {
            if (!groupID || !this.groups.has(groupID)) {
                groupID = this.groups.keys().next().value!
            }

            const group = this.groups.get(groupID)!
            const task = group.shift()!
            if (group.length === 0) {
                this.groups.delete(groupID)
            }

            try {
                await task()
            } catch (err) {
                console.error('Task failed:', err)
            }
        }

        this.activeRunnerCount--
    }

    async addTask(groupID: string, task: Task) {
        const group = this.groups.get(groupID)
        if (group) {
            group.push(task)
        } else {
            this.groups.set(groupID, [task])
        }

        if (this.activeRunnerCount < this.maxConcurrentRunners) {
            await this.run()
        }
    }

    public async runWithNext<T>({
        getNext,
        initCtx,
        onFailure,
        groupID,
    }: {
        getNext: (ctx: T) => Task<T, void> | undefined
        initCtx: T
        onFailure?: (err: Error) => void
        groupID: string
    }) {
        await this.addTask(groupID, () => this.runWithNextRunner({ getNext, onFailure, initCtx }))
    }
}
