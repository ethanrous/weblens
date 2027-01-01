import type { TaskType } from './task'

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export interface WsMessage<T = any> {
    content: T
    eventTag: WsEvent
    subscribeKey: string
    sentTime: number
    taskType?: TaskType
    taskStartTime?: number
    error?: string
}

export enum WsEvent {
    BackupCompleteEvent = 'backupComplete',
    BackupFailedEvent = 'backupFailed',
    BackupProgressEvent = 'backupProgress',
    ErrorEvent = 'error',
    FileCreatedEvent = 'fileCreated',
    FileDeletedEvent = 'fileDeleted',
    FileScanCompleteEvent = 'fileScanComplete',
    FileScanStartedEvent = 'fileScanStarted',
    FileScanFailedEvent = 'fileScanFailedEvent',
    FileScanCancelledEvent = 'fileScanCancelledEvent',
    FileUpdatedEvent = 'fileUpdated',
    FolderScanCompleteEvent = 'folderScanComplete',
    RemoteConnectionChangedEvent = 'remoteConnectionChanged',
    RestoreCompleteEvent = 'restoreComplete',
    RestoreFailedEvent = 'restoreFailed',
    RestoreProgressEvent = 'restoreProgress',
    RestoreStartedEvent = 'restoreStarted',
    ServerGoingDownEvent = 'goingDown',
    StartupProgressEvent = 'startupProgress',
    TaskCanceledEvent = 'taskCanceled',
    TaskCompleteEvent = 'taskComplete',
    TaskCreatedEvent = 'taskCreated',
    TaskFailedEvent = 'taskFailure',
    ZipProgressEvent = 'createZipProgress',
}

export enum WsAction {
    CancelTask = 'cancelTask',
    ReportError = 'showWebError',
    ScanDirectory = 'scanDirectory',
    Subscribe = 'subscribe',
    Unsubscribe = 'unsubscribe',
    RefreshTower = 'refreshTower',
}

export enum WsSubscriptionType {
    Folder = 'folderSubscribe',
    System = 'systemSubscribe',
    Task = 'taskSubscribe',
    User = 'userSubscribe',
}
