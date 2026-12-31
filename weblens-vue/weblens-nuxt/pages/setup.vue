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
            v-if="isBlank"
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
            v-if="isBlank"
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
            v-if="isBlank"
            label="Restore from a backup"
            type="light"
            :selected="false"
            @click="startRestore"
        />

        <div
            v-else
            :class="{ 'flex w-110 flex-col gap-3 rounded border p-4 text-sm': true }"
        >
            <h4>This server waits for a restore</h4>
            <template v-if="towerStore.restoreCode">
                <ol :class="{ 'flex list-decimal flex-col gap-2 pl-6': true }">
                    <li>Keep the old server off, because this one gets its ID and its keys.</li>
                    <li>On the backup server, open Settings > Backups and press "Restore" at the lost server.</li>
                    <li>Enter the address of this server and this code. It is only shown once.</li>
                </ol>
                <CopyBox :text="towerStore.restoreCode" />
            </template>
            <span v-else>Its code was only shown once.</span>
            <span>
                When the restore is done, this page shows the sign in. If it is interrupted, start it again on the
                backup server with the same code.
            </span>
            <span>
                To give up the restore or to get a new code, restart this server. If it still waits after that, stop it
                and empty its database and its data folder.
            </span>
        </div>
    </div>
</template>

<script setup lang="ts">
import Logo from '~/components/atom/Logo.vue'
import WeblensInput from '~/components/atom/WeblensInput.vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import CopyBox from '~/components/molecule/CopyBox.vue'
import { IconArrowRight } from '@tabler/icons-vue'
import { useIntervalFn } from '@vueuse/core'
import { useWeblensAPI } from '~/api/AllApi'
import useLocationStore from '~/stores/location'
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
    formError.value = ''

    try {
        towerStore.restoreCode = (await useWeblensAPI().TowersAPI.startRestore()).data
        await towerStore.refreshTowerInfo()
    } catch (err) {
        formError.value = new WLError(err as AxiosError).message ?? 'Failed to start the restore.'
    }
}

useIntervalFn(() => {
    if (!isBlank.value) towerStore.refreshTowerInfo()
}, 3000)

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
