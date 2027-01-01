import { WsEvent, type WsMessage } from './websocket'

export interface Backup {
    bytesCopied: number
    bytesTotal: number
    startTime: number
    ended: boolean
    error?: string
    // Paths that a restore could not create. Null if nothing was sent, because the server already was the core.
    missingFiles?: string[] | null
}

export interface BackupWsMsg {
    // The core that this server backs up, or the server that backs up this one
    coreID?: string
    backupServerID?: string
    totalBytesCopied?: number
    totalBytesToCopy?: number
    error?: string
    missingFiles?: string[] | null
}

export function backupFromWsMsg(msg: WsMessage<BackupWsMsg>): Backup {
    return {
        bytesCopied: msg.content.totalBytesCopied ?? 0,
        bytesTotal: msg.content.totalBytesToCopy ?? 0,
        startTime: msg.taskStartTime ?? 0,
        ended: msg.eventTag !== WsEvent.BackupProgressEvent && msg.eventTag !== WsEvent.RestoreProgressEvent,
        error: msg.content.error,
        missingFiles: msg.content.missingFiles,
    }
}
