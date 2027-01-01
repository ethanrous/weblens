import useFilesStore from '~/stores/files'
import useLocationStore from '~/stores/location'
import { backupFromWsMsg } from '~/types/backupTypes'
import { TaskType, type TaskParams } from '~/types/task'
import { UserPermissions } from '~/types/user'
import WeblensFile from '~/types/weblensFile'
import { WsEvent, type WsMessage } from '~/types/websocket'

function handleModified(msg: WsMessage) {
    if (!msg.content?.fileInfo) {
        return
    }

    if (msg.content.fileInfo.id === useLocationStore().activeFolderID) {
        return
    }

    if (useLocationStore().isInTimeline || useLocationStore().search) {
        console.debug('Ignoring file from websocket update update - in timeline or search mode')

        return
    }

    // Don't update the trash file unless we're currently in the trash.
    if (!useLocationStore().isInTrash && msg.content.fileInfo.id === useUserStore().user.trashID) {
        return
    }

    if (msg.content.mediaData) {
        useMediaStore().addMedia(msg.content.mediaData)
    }

    if (msg.content.fileInfo.parentID !== useLocationStore().activeFolderID) {
        useFilesStore().removeFiles(msg.content.fileInfo.id)
    } else {
        useFilesStore().addFile(msg.content.fileInfo)
    }
}

function handleFileScan(msg: WsMessage) {
    if (!msg.content) {
        return
    }

    const targetFile = new WeblensFile({ portablePath: msg.content.taskJobTarget, isDir: true })

    useTasksStore().upsertTask(msg.subscribeKey, {
        taskID: msg.subscribeKey,
        taskType: TaskType.ScanDirectory,

        percentComplete: msg.content.percentProgress,
        countComplete: msg.content.tasksComplete,
        countTotal: msg.content.tasksTotal,
        tasksFailed: msg.content.tasksFailed,
        executionTime: msg.content.runtime,

        target: targetFile,
    })
}

export function handleWebsocketMessage(msg: WsMessage) {
    if (msg.error) {
        console.error('WebSocket error:', msg.error)
        return
    }

    if (msg.eventTag.toLowerCase().includes('fail')) {
        console.error('WebSocket message received at', new Date(msg.sentTime).toISOString(), ':', JSON.stringify(msg))
    } else {
        console.debug('WebSocket message received at', new Date(msg.sentTime).toISOString(), ':', JSON.stringify(msg))
    }

    switch (msg.eventTag) {
        case WsEvent.FileCreatedEvent:
            if (msg.content?.fileInfo) {
                useFilesStore().addFile(msg.content.fileInfo)
            }
            break

        case WsEvent.FileUpdatedEvent:
            handleModified(msg)
            break

        case WsEvent.FileDeletedEvent:
            if (msg.content?.fileInfo?.id) {
                useFilesStore().removeFiles(msg.content.fileInfo.id)
            }
            break

        case WsEvent.TaskCreatedEvent: {
            let taskParams: TaskParams
            if (msg.taskType === TaskType.ScanDirectory) {
                handleFileScan(msg)

                break
            } else if (msg.taskType === TaskType.CreateZip) {
                taskParams = {
                    taskID: msg.subscribeKey,
                    taskType: TaskType.CreateZip,

                    bytesSoFar: 0,
                    bytesTotal: 0,
                    completedFiles: 0,
                    speedBytes: 0,
                    totalFiles: 0,
                }
            } else {
                console.warn('Unknown task type for TaskCreatedEvent:', msg.taskType)
                break
            }

            useTasksStore().upsertTask(msg.subscribeKey, taskParams)
            break
        }

        case WsEvent.TaskCanceledEvent: {
            useTasksStore().cancelTask(msg.subscribeKey)

            break
        }

        case WsEvent.TaskFailedEvent: {
            useTasksStore().failTask(msg.subscribeKey, { tasksFailed: msg.content?.failedCount })

            break
        }

        case WsEvent.FileScanStartedEvent:
        case WsEvent.FileScanFailedEvent:
        case WsEvent.FileScanCompleteEvent: {
            handleFileScan(msg)
            break
        }

        case WsEvent.TaskCompleteEvent:
        case WsEvent.FolderScanCompleteEvent: {
            if (msg.taskType === TaskType.ScanDirectory) {
                handleFileScan(msg)
            }

            useTasksStore().setTaskComplete(msg.subscribeKey, msg.content)
            break
        }

        case WsEvent.ZipProgressEvent: {
            if (!msg.content) {
                break
            }

            useTasksStore().upsertTask(msg.subscribeKey, {
                taskID: msg.subscribeKey,
                taskType: TaskType.CreateZip,

                bytesSoFar: msg.content.bytesSoFar,
                bytesTotal: msg.content.bytesTotal,
                completedFiles: msg.content.completedFiles,
                speedBytes: msg.content.speedBytes,
                totalFiles: msg.content.totalFiles,
            })

            break
        }

        case WsEvent.RemoteConnectionChangedEvent: {
            if (useUserStore().user.permissionLevel >= UserPermissions.OWNER) {
                useRemotesStore().refreshRemotes()
            }

            // Its next event brings the progress back, if the backup still runs
            if (msg.content.role === TowerRole.BACKUP && !msg.content.online) {
                const { backups } = useRemotesStore()
                backups.delete(TowerRole.BACKUP + msg.content.towerID)

                const restore = backups.get(TowerRole.RESTORE)
                if (restore && !restore.ended) {
                    restore.ended = true
                    restore.error = 'The connection to the backup server was lost.'
                }
            }

            break
        }

        case WsEvent.BackupProgressEvent:
        case WsEvent.BackupFailedEvent:
        case WsEvent.BackupCompleteEvent: {
            const { coreID, backupServerID } = msg.content
            const remote = coreID ? TowerRole.CORE + coreID : TowerRole.BACKUP + backupServerID
            useRemotesStore().backups.set(remote, backupFromWsMsg(msg))

            if (msg.eventTag === WsEvent.BackupCompleteEvent) {
                useRemotesStore().refreshRemotes()
            }

            break
        }

        case WsEvent.RestoreProgressEvent:
        case WsEvent.RestoreFailedEvent:
        case WsEvent.RestoreCompleteEvent:
            // Without a core, it is the restore of this server
            useRemotesStore().backups.set(TowerRole.RESTORE + (msg.content.coreID ?? ''), backupFromWsMsg(msg))
            break

        default:
            console.warn('Unhandled WebSocket event:', msg.eventTag)
    }
}
