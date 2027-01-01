<template>
    <div
        v-if="role && role !== TowerRole.CORE"
        :class="{ 'flex h-screen w-screen flex-col items-center overflow-y-auto px-4 *:max-w-full *:shrink-0': true }"
    >
        <div class="mt-[4vh] mb-[20vh] flex w-full justify-center text-center">
            <Logo :size="100" />
            <h1 class="xs:inline-block mt-auto hidden">EBLENS</h1>
        </div>

        <form
            v-if="showSetup"
            id="general-info"
            :class="{
                'mx-auto flex h-max w-110 min-w-0 flex-col gap-3 overflow-hidden rounded border p-4': true,
            }"
        >
            <span>Name this Weblens server</span>
            <WeblensInput
                v-model:value="serverName"
                placeholder="Server Name"
                auto-focus
                square-size="{44}"
                auto-complete="server-address"
            />

            <span>Create a server owner account</span>
            <WeblensInput
                v-model:value="ownerDisplayName"
                key-name="John Doe"
                placeholder="Owner Display Name"
                square-size="{44}"
                auto-complete="owner-username"
            />
            <WeblensInput
                key-name="john_doe"
                placeholder="Owner Username"
                square-size="{44}"
                auto-complete="owner-username"
                :value="ownerUsername"
                @update:value="
                    (u) => {
                        ownerUsername = u
                            .toLowerCase()
                            .replace(/ /g, '_')
                            .replace(/[^a-z0-9_]/g, '')
                        usernameSetManually = u.length > 0
                    }
                "
            />

            <WeblensInput
                v-model:value="ownerPassword"
                placeholder="Owner Password"
                square-size="{44}"
                password
                auto-complete="owner-password"
                @submit="setUpServer"
            />
            <span
                v-if="formError"
                class="text-center text-red-500"
            >
                {{ formError }}
            </span>
        </form>

        <WeblensButton
            v-if="showSetup"
            :label="loading ? 'Setting up...' : 'Set up server'"
            :square-size="50"
            :disabled="!canSubmit"
            center-content
            :class="{ 'mt-4 mb-3 w-110': true }"
            @click="setUpServer"
        >
            <template #rightIcon>
                <IconArrowRight />
            </template>
        </WeblensButton>

        <WeblensButton
            v-if="showSetup"
            label="Restore from a backup"
            type="light"
            :selected="false"
            @click="showRestore = true"
        />

        <div
            v-else
            :class="{ 'flex w-150 flex-col gap-3 rounded border p-4 text-sm': true }"
        >
            <h4>Restore from a backup</h4>
            <template v-if="restore">
                <BackupProgress
                    :backup="restore"
                    label="Restoring this server"
                />
                <span>When the restore finishes, you'll be redirected to the sign-in page.</span>
            </template>
            <template v-else>
                <ol
                    v-if="isBlank || towerStore.restoreCode"
                    :class="{ 'flex list-decimal flex-col gap-2 pl-6': true }"
                >
                    <li>Keep the old server off, because this one gets its ID and its keys.</li>
                    <li>On the backup server, open Settings > Backups and press "Restore" at the lost server.</li>
                    <li>Enter the address of this server and the code from this page. It is only shown once.</li>
                </ol>
                <span v-else>The restore code is only shown once. To get a new one, restart this server.</span>
                <CopyBox
                    v-if="!isBlank && towerStore.restoreCode"
                    :text="towerStore.restoreCode"
                />
                <span>When the restore finishes, you'll be redirected to the sign-in page.</span>
                <div
                    v-if="isBlank"
                    :class="{ 'flex justify-end gap-2': true }"
                >
                    <WeblensButton
                        label="Back"
                        type="outline"
                        @click="showRestore = false"
                    />
                    <WeblensButton
                        label="Start restore"
                        @click="startRestore"
                    />
                </div>
                <span v-else>
                    To give up the restore, restart this server. If it still waits after that, stop it and empty its
                    database and its data folder.
                </span>
                <span
                    v-if="restoreError"
                    :class="{ 'text-danger wrap-anywhere': true }"
                >
                    {{ restoreError }}
                </span>
            </template>
        </div>
    </div>
</template>

<script setup lang="ts">
import Logo from '~/components/atom/Logo.vue'
import WeblensInput from '~/components/atom/WeblensInput.vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import BackupProgress from '~/components/molecule/BackupProgress.vue'
import CopyBox from '~/components/molecule/CopyBox.vue'
import { IconArrowRight } from '@tabler/icons-vue'
import { useWebSocket } from '@vueuse/core'
import { useWeblensAPI } from '~/api/AllApi'
import { API_WS_ENDPOINT } from '~/api/ApiEndpoint'
import useLocationStore from '~/stores/location'
import { backupFromWsMsg, type Backup } from '~/types/backupTypes'
import { WsEvent, type WsMessage } from '~/types/websocket'
import { WLError } from '~/types/wlError'
import type { AxiosError } from 'axios'

const towerStore = useTowerStore()

// Hook into location store to ensure redirects work
// properly before and after setup
useLocationStore()

const role = computed(() => towerStore.towerInfo?.role)
// Otherwise it waits for a restore
const isBlank = computed(() => role.value === TowerRole.UNINITIALIZED)

const serverName = ref('')
const ownerDisplayName = ref('')
const ownerUsername = ref('')
const ownerPassword = ref('')
const formError = ref('')
const loading = ref(false)

const usernameSetManually = ref(false)

const showRestore = ref(false)
const showSetup = computed(() => isBlank.value && !showRestore.value)
const restore = shallowRef<Backup>()
const restoreError = ref('')

const canSubmit = computed(
    () =>
        !loading.value &&
        serverName.value !== '' &&
        ownerDisplayName.value !== '' &&
        ownerUsername.value !== '' &&
        ownerPassword.value.length >= 6,
)

function setUpServer() {
    if (!canSubmit.value) return

    loading.value = true
    formError.value = ''

    useWeblensAPI()
        .TowersAPI.initializeTower({
            name: serverName.value,
            fullName: ownerDisplayName.value,
            username: ownerUsername.value,
            password: ownerPassword.value,
        })
        // A full page load gets the owner, who is signed in now
        .then(() => reloadNuxtApp({ path: '/', force: true }))
        .catch((err: AxiosError) => {
            formError.value = new WLError(err).message ?? 'Failed to set up the server.'
            loading.value = false
        })
}

async function startRestore() {
    restoreError.value = ''

    try {
        towerStore.restoreCode = (await useWeblensAPI().TowersAPI.startRestore()).data
        await towerStore.refreshTowerInfo()
    } catch (err) {
        restoreError.value = new WLError(err as AxiosError).message ?? 'Failed to start the restore.'
    }
}

// Nobody can sign in before the end of the restore, so this page has its own websocket
const websocketURL = computed(() => (role.value === TowerRole.RESTORE ? `${API_WS_ENDPOINT}/setup` : undefined))

useWebSocket(websocketURL, {
    autoReconnect: { delay: 3000 },
    onMessage(_, event) {
        const msg: WsMessage = JSON.parse(event.data)

        if (msg.eventTag === WsEvent.RestoreProgressEvent) {
            restore.value = backupFromWsMsg(msg)
            restoreError.value = ''
        } else if (msg.eventTag === WsEvent.RestoreFailedEvent) {
            restore.value = undefined
            restoreError.value = `The restore failed: ${msg.content.error}`
        } else if (msg.eventTag === WsEvent.RemoteConnectionChangedEvent && !msg.content.online && restore.value) {
            restore.value = undefined
            restoreError.value = 'The connection to the backup server was lost.'
        }
    },
    // The server closes it at the end of the restore, or when it restarts
    async onDisconnected() {
        await towerStore.refreshTowerInfo()
        restore.value = undefined
    },
})

watchEffect(() => {
    if (ownerDisplayName.value.length > 0 && !usernameSetManually.value) {
        ownerUsername.value = ownerDisplayName.value
            .toLowerCase()
            .replace(/[^a-z0-9]/g, '_')
            .replace(/_+/g, '_')
            .replace(/^_+|_+$/g, '')
    }
})
</script>
