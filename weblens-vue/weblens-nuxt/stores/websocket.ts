import { useWebSocket } from '@vueuse/core'
import type { AxiosError } from 'axios'
import { defineStore } from 'pinia'
import { useWeblensAPI } from '~/api/AllApi'
import { API_WS_ENDPOINT } from '~/api/ApiEndpoint'
import { handleWebsocketMessage } from '~/api/websocketHandlers'
import type { WsMessage } from '~/types/websocket'
import { useReconnectListener } from '~/composables/useReconnectListener'

const useWebsocketStore = defineStore('websocket', () => {
    const userStore = useUserStore()
    const towerStore = useTowerStore()

    // Nobody has a login on a server that waits for a restore, but its setup page gets the progress
    const canConnect = computed(() => userStore.loggedIn || towerStore.towerInfo?.role === TowerRole.RESTORE)
    const url = computed(() => (canConnect.value ? API_WS_ENDPOINT : undefined))

    const {
        status,
        data,
        send: sendRaw,
    } = useWebSocket(url, {
        autoReconnect: { delay: 3000 },
        // The page closes with the code 1000. Otherwise the session or the restore may have ended, and only a request can tell
        onDisconnected(_, { code }) {
            if (code === 1000) return
            if (!userStore.loggedIn) return towerStore.refreshTowerInfo()

            useWeblensAPI()
                .UsersAPI.getUser()
                .catch((err: AxiosError) => err.status === 401 && reloadNuxtApp({ force: true }))
        },
    })

    const hasConnected = ref(false)

    watch(data, () => {
        const msg: WsMessage = JSON.parse(data.value)
        handleWebsocketMessage(msg)
    })

    watch(status, (newStatus) => {
        // Without events, the progress stands still. After a reconnect, the server sends the state of its own backups again.
        if (newStatus === 'CONNECTING') useRemotesStore().backups.clear()
        if (newStatus !== 'OPEN') return

        if (hasConnected.value) {
            console.debug('WebSocket reconnected, replaying subscriptions')
            useReconnectListener().replay(send)
        }

        hasConnected.value = true
    })

    function send(data: object) {
        const dataStr = JSON.stringify(data)
        sendRaw(dataStr)

        console.debug('Sent websocket message:', data)
    }

    return { status, data, send }
})

export default useWebsocketStore
