import type { DeleteRemoteRoleEnum, LaunchBackupRoleEnum, TowerInfo } from '@ethanrous/weblens-api'
import { defineStore } from 'pinia'
import { useWeblensAPI } from '~/api/AllApi'
import useConfirmDialog from '~/stores/confirm'
import type { Backup } from '~/types/backupTypes'

export enum TowerRole {
    CORE = 'core',
    BACKUP = 'backup',
    UNINITIALIZED = 'init',
    // A new server that waits for the data of a lost one
    RESTORE = 'restore',
}

export const useTowerStore = defineStore('tower', () => {
    const {
        data: towerInfo,
        refresh,
        error,
    } = useAsyncData(
        'tower',
        async () => {
            const towerRes = await useWeblensAPI().TowersAPI.getServerInfo()
            return towerRes.data
        },
        { immediate: true, lazy: false },
    )

    watch(error, (err) => {
        if (err) {
            console.error('Error fetching tower info:', err)
            setTimeout(() => {
                refresh()
            }, 5000) // Retry after 5 seconds
        }
    })

    // The setup page closes while the server does not answer, and the server shows the code only once
    const restoreCode = ref('')

    return {
        towerInfo,
        restoreCode,
        refreshTowerInfo: refresh,
    }
})

export const useRemotesStore = defineStore('remotes', () => {
    // A server is here twice if the two servers back up each other, once with each role
    const remotes = shallowRef<TowerInfo[]>([])

    // The newest backup of each remote, and the newest restore under the role `restore`. The key is the role and the ID, because two servers can back up each other. The restore of this server has no ID.
    const backups = reactive(new Map<string, Backup>())

    async function refreshRemotes() {
        const { data } = await useWeblensAPI().TowersAPI.getRemotes()
        remotes.value = data
    }

    async function launchBackup(remote: TowerInfo) {
        await useWeblensAPI().TowersAPI.launchBackup(remote.id, remote.role as LaunchBackupRoleEnum)
    }

    function confirmRemove(remote: TowerInfo, actionVerb: string) {
        useConfirmDialog().open({
            actionVerb,
            actionItemName: remote.name,
            actionNote:
                remote.role === TowerRole.CORE
                    ? 'Its copy stays on the disk, but cannot be restored any more. Keep a lost server in the list until it is restored.'
                    : '',
            onAccept: async () => {
                await useWeblensAPI().TowersAPI.deleteRemote(remote.id, remote.role as DeleteRemoteRoleEnum)
                await refreshRemotes()
            },
        })
    }

    return {
        remotes,
        backups,
        refreshRemotes,
        launchBackup,
        confirmRemove,
    }
})
