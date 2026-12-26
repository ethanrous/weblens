type Task = () => Promise<void>

export default class TaskQueue {
    // The waiting tasks of each group, with the group that has waited longest first.
    private groups: Map<string, Task[]> = new Map()
    private activeRunnerCount: number = 0

    constructor(private maxConcurrentRunners: number) {}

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

    addTask(groupID: string, task: Task) {
        const group = this.groups.get(groupID)
        if (group) {
            group.push(task)
        } else {
            this.groups.set(groupID, [task])
        }

        if (this.activeRunnerCount < this.maxConcurrentRunners) {
            void this.run()
        }
    }
}
