import { WsEvent, type WsMessage } from './websocket'

export interface Backup {
    bytesCopied: number
    bytesTotal: number
    startTime: number
    ended: boolean
    error?: string
}

export interface BackupWsMsg {
    // The core that this server backs up, or the server that backs up this one
    coreID?: string
    backupServerID?: string
    totalBytesCopied?: number
    totalBytesToCopy?: number
    error?: string
}

export function backupFromWsMsg(msg: WsMessage<BackupWsMsg>): Backup {
    return {
        bytesCopied: msg.content.totalBytesCopied ?? 0,
        bytesTotal: msg.content.totalBytesToCopy ?? 0,
        startTime: msg.taskStartTime ?? 0,
        ended: msg.eventTag === WsEvent.BackupCompleteEvent || msg.eventTag === WsEvent.BackupFailedEvent,
        error: msg.content.error,
    }
}
