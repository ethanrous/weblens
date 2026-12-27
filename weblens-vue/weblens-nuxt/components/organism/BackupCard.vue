<template>
    <div :class="{ 'bg-card-background-primary flex flex-col gap-4 rounded-lg border p-4': true }">
        <div :class="{ 'flex flex-wrap items-center gap-4': true }">
            <div
                :class="{
                    'flex h-14 w-14 shrink-0 items-center justify-center rounded-xl': true,
                    'bg-valid/20 text-valid': remote.online,
                    'bg-danger/20 text-danger': !remote.online,
                }"
            >
                <IconServer :size="28" />
            </div>
            <div :class="{ 'min-w-0 flex-1': true }">
                <h3 :class="{ 'wrap-anywhere': true }">{{ remote.name }}</h3>
                <WebsocketStatus
                    :ws-status="remote.online ? 'OPEN' : 'CLOSED'"
                    show-as-text
                    :size="10"
                />
            </div>
            <div :class="{ 'ml-auto flex flex-wrap justify-end gap-2': true }">
                <WeblensButton
                    v-if="isCore && !remote.online"
                    label="Reconnect"
                    type="outline"
                    @click="reconnect"
                >
                    <IconRefresh :size="18" />
                </WeblensButton>
                <WeblensButton
                    label="Backup Now"
                    :disabled="isRunning || (!isCore && !remote.online)"
                    @click="remotesStore.launchBackup(remote)"
                >
                    <IconCloudUpload :size="18" />
                </WeblensButton>
                <WeblensButton
                    flavor="danger"
                    @click="
                        remotesStore.confirmRemove(remote, isCore ? 'stop backing up' : 'refuse further backups by')
                    "
                >
                    <IconTrash :size="18" />
                </WeblensButton>
            </div>
        </div>

        <div :class="{ 'grid grid-cols-2 gap-4': true }">
            <div :class="{ 'rounded-lg border p-4': true }">
                <div :class="{ 'text-text-secondary mb-1 flex items-center gap-2 text-sm': true }">
                    <IconDatabase :size="16" />
                    Backup Size
                </div>
                <span :class="{ 'text-2xl font-semibold': true }">{{ humanBytesStr(remote.backupSize) }}</span>
            </div>
            <div :class="{ 'rounded-lg border p-4': true }">
                <div :class="{ 'text-text-secondary mb-1 flex items-center gap-2 text-sm': true }">
                    <IconClock :size="16" />
                    Last Backup
                </div>
                <span
                    :class="{ 'text-2xl font-semibold': true }"
                    :title="remote.lastBackup ? new Date(remote.lastBackup).toLocaleString() : undefined"
                >
                    {{ remote.lastBackup ? relativeTimeAgo(remote.lastBackup, now) : 'Never' }}
                </span>
            </div>
        </div>

        <div v-if="backup && isRunning">
            <div :class="{ 'text-text-secondary mb-2 flex justify-between text-sm': true }">
                <span v-if="backup.bytesTotal === 0">Looking for changes</span>
                <span v-else>
                    {{ humanBytesStr(backup.bytesCopied) }} of {{ humanBytesStr(backup.bytesTotal) }},
                    {{ humanBytesStr(bytesPerSecond) }}/s
                </span>
                <span>{{ humanDuration(now - backup.startTime) }}</span>
            </div>
            <ProgressSquare
                :progress="(backup.bytesCopied / backup.bytesTotal) * 100"
                :class="{ 'h-3 w-full': true }"
            />
        </div>
        <span
            v-else-if="backup?.error"
            :class="{ 'text-danger wrap-anywhere': true }"
        >
            The last backup failed: {{ backup.error }}
        </span>

        <CopyBox
            v-if="isCore"
            :text="remote.coreAddress"
        >
            <IconWorldWww :size="18" />
        </CopyBox>
    </div>
</template>

<script setup lang="ts">
import type { TowerInfo } from '@ethanrous/weblens-api'
import {
    IconClock,
    IconCloudUpload,
    IconDatabase,
    IconRefresh,
    IconServer,
    IconTrash,
    IconWorldWww,
} from '@tabler/icons-vue'
import { useTimestamp } from '@vueuse/core'
import ProgressSquare from '~/components/atom/ProgressSquare.vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import WebsocketStatus from '~/components/atom/WebsocketStatus.vue'
import CopyBox from '~/components/molecule/CopyBox.vue'
import useWebsocketStore from '~/stores/websocket'
import { WsAction } from '~/types/websocket'
import { humanBytesStr, humanDuration } from '~/util/humanBytes'
import { relativeTimeAgo } from '~/util/relativeTime'

const { remote } = defineProps<{ remote: TowerInfo }>()

const remotesStore = useRemotesStore()
const websocketStore = useWebsocketStore()
const now = useTimestamp({ interval: 1000 })

// Otherwise it is a server that backs up this one
const isCore = computed(() => remote.role === TowerRole.CORE)

const backup = computed(() => remotesStore.backups.get(remote.role + remote.id))
// The event at the end of a backup is lost while the websocket is closed
const isRunning = computed(
    () => backup.value !== undefined && !backup.value.ended && remote.lastBackup < backup.value.startTime,
)

const bytesPerSecond = computed(() => {
    if (!backup.value) return 0
    return Math.round((backup.value.bytesCopied * 1000) / Math.max(now.value - backup.value.startTime, 1000))
})

function reconnect() {
    websocketStore.send({ action: WsAction.RefreshTower, content: { towerID: remote.id } })
}
</script>
