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
                <template v-if="isLost">
                    <WeblensButton
                        label="Restore"
                        type="outline"
                        :disabled="!!running"
                        @click="showRestore = !showRestore"
                    >
                        <IconRestore :size="18" />
                    </WeblensButton>
                    <WeblensButton
                        label="Reconnect"
                        type="outline"
                        @click="reconnect"
                    >
                        <IconRefresh :size="18" />
                    </WeblensButton>
                </template>
                <WeblensButton
                    label="Backup Now"
                    :disabled="!!running || (!isCore && !remote.online)"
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

        <div :class="{ 'grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-4': true }">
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

        <div v-if="running">
            <div :class="{ 'text-text-secondary mb-2 flex justify-between text-sm': true }">
                <span v-if="running.bytesCopied === running.bytesTotal">
                    {{ running === restore ? 'Restoring the server' : 'Looking for changes' }}
                </span>
                <span v-else>
                    {{ humanBytesStr(running.bytesCopied) }} of {{ humanBytesStr(running.bytesTotal) }},
                    {{ humanBytesStr(bytesPerSecond) }}/s
                </span>
                <span>{{ humanDuration(now - running.startTime) }}</span>
            </div>
            <ProgressSquare
                :progress="(running.bytesCopied / running.bytesTotal) * 100"
                :class="{ 'h-3 w-full': true }"
            />
        </div>
        <span
            v-else-if="isLost && restore?.error && remote.lastBackup < restore.startTime"
            :class="{ 'text-danger wrap-anywhere': true }"
        >
            The last restore failed: {{ restore.error }}
        </span>
        <span
            v-else-if="backup?.error"
            :class="{ 'text-danger wrap-anywhere': true }"
        >
            The last backup failed: {{ backup.error }}
        </span>

        <span v-if="!isLost && restore?.missingFiles">
            The restore that started {{ relativeTimeAgo(restore.startTime, now) }} is complete. Everybody has to sign in
            again, and thumbnails come back in the background.
        </span>
        <span v-else-if="!isLost && restore?.missingFiles === null">
            The restore that started {{ relativeTimeAgo(restore.startTime, now) }} sent nothing, because the server at
            this address already is {{ remote.name }}. If you repeated a restore, it is complete, and the log of the new
            server names the files that are missing. If this is the old server, turn it off and restore to the new one.
        </span>

        <div v-if="restore?.missingFiles?.length">
            <span :class="{ 'text-danger': true }">
                These files could not be restored, the log of the new server has all of them with the reasons:
            </span>
            <ul :class="{ 'max-h-60 overflow-y-auto text-sm wrap-anywhere': true }">
                <li
                    v-for="file in restore.missingFiles"
                    :key="file"
                >
                    {{ new PortablePath(file).parts.join('/') }}
                </li>
            </ul>
        </div>

        <ServerForm
            v-if="isLost && showRestore"
            v-model:address="newAddress"
            v-model:secret="code"
            title='Open the new server, choose "Restore from a backup", and enter its address and its code.'
            secret-name="Code of the new server"
            label="Start restore"
            @submit="startRestore"
        >
            <span>If several servers back up {{ remote.name }}, restore it from the one with the newest backup.</span>
            <span>The server at this address gets the whole copy, with password hashes and keys, so check it.</span>
            <span
                v-if="/^\s*http:/i.test(newAddress)"
                :class="{ 'text-danger': true }"
            >
                Over http, the copy travels unencrypted.
            </span>
        </ServerForm>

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
    IconRestore,
    IconServer,
    IconTrash,
    IconWorldWww,
} from '@tabler/icons-vue'
import { useTimestamp } from '@vueuse/core'
import { useWeblensAPI } from '~/api/AllApi'
import ProgressSquare from '~/components/atom/ProgressSquare.vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import WebsocketStatus from '~/components/atom/WebsocketStatus.vue'
import CopyBox from '~/components/molecule/CopyBox.vue'
import ServerForm from '~/components/molecule/ServerForm.vue'
import useWebsocketStore from '~/stores/websocket'
import { PortablePath } from '~/types/portablePath'
import { WsAction } from '~/types/websocket'
import { humanBytesStr, humanDuration } from '~/util/humanBytes'
import { relativeTimeAgo } from '~/util/relativeTime'

const { remote } = defineProps<{ remote: TowerInfo }>()

const remotesStore = useRemotesStore()
const websocketStore = useWebsocketStore()
const now = useTimestamp({ interval: 1000 })

// Otherwise it is a server that backs up this one
const isCore = computed(() => remote.role === TowerRole.CORE)
// Only a core that is off can be restored, because the new server gets its ID
const isLost = computed(() => isCore.value && !remote.online)

const backup = computed(() => remotesStore.backups.get(remote.role + remote.id))
const restore = computed(() => (isCore.value ? remotesStore.backups.get(TowerRole.RESTORE + remote.id) : undefined))
// The event at the end of a backup is lost while the websocket is closed
const running = computed(() =>
    [restore.value, backup.value].find((b) => b && !b.ended && remote.lastBackup < b.startTime),
)

const bytesPerSecond = computed(() => {
    if (!running.value) return 0
    return Math.round((running.value.bytesCopied * 1000) / Math.max(now.value - running.value.startTime, 1000))
})

const showRestore = ref(false)
const newAddress = ref('')
const code = ref('')

async function startRestore() {
    await useWeblensAPI().TowersAPI.restoreCore(remote.id, {
        address: newAddress.value.trim(),
        code: code.value.trim(),
    })
    showRestore.value = false
}

function reconnect() {
    websocketStore.send({ action: WsAction.RefreshTower, content: { towerID: remote.id } })
}
</script>
