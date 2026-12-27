<template>
    <div :class="{ 'flex flex-col gap-3': true }">
        <h3 :class="{ 'mb-1 border-b pb-2': true }">Backups</h3>

        <h4>Servers that this server backs up</h4>
        <BackupCard
            v-for="core in cores"
            :key="core.id"
            :remote="core"
        />

        <form :class="{ 'flex w-110 max-w-full flex-col gap-2 rounded border p-4': true }">
            <span>Add a server</span>
            <WeblensInput
                v-model:value="address"
                placeholder="Server Address, e.g. https://weblens.example.com"
            />
            <WeblensInput
                v-model:value="apiKey"
                placeholder="API Key of the owner of that server"
                password
                @submit="addCore"
            />
            <WeblensButton
                label="Add Server"
                fill-width
                center-content
                :disabled="!address || !apiKey"
                @click="addCore"
            >
                <IconServer />
            </WeblensButton>
            <span
                v-if="addError"
                :class="{ 'text-danger wrap-anywhere': true }"
            >
                {{ addError }}
            </span>
        </form>

        <Divider />

        <h4 :class="{ 'mt-4': true }">Servers that back up this server</h4>
        <span
            v-if="backupServers.length === 0"
            :class="{ 'text-text-secondary': true }"
        >
            None. Add this server on another one to have a copy there.
        </span>
        <BackupCard
            v-for="server in backupServers"
            :key="server.id"
            :remote="server"
        />
    </div>
</template>

<script setup lang="ts">
import { IconServer } from '@tabler/icons-vue'
import { useIntervalFn } from '@vueuse/core'
import type { AxiosError } from 'axios'
import { useWeblensAPI } from '~/api/AllApi'
import Divider from '~/components/atom/Divider.vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import WeblensInput from '~/components/atom/WeblensInput.vue'
import BackupCard from '~/components/organism/BackupCard.vue'
import { WLError } from '~/types/wlError'

const remotesStore = useRemotesStore()

const cores = computed(() => remotesStore.remotes.filter((r) => r.role === TowerRole.CORE))
const backupServers = computed(() => remotesStore.remotes.filter((r) => r.role === TowerRole.BACKUP))

const address = ref('')
const apiKey = ref('')
const addError = ref<string>()

async function addCore() {
    addError.value = undefined

    try {
        await useWeblensAPI().TowersAPI.createRemote({
            role: TowerRole.CORE,
            coreAddress: address.value.trim(),
            usingKey: apiKey.value.trim(),
        })
    } catch (err) {
        addError.value = new WLError(err as AxiosError).message ?? 'Failed to add the server.'
        return
    }

    address.value = ''
    apiKey.value = ''
    await remotesStore.refreshRemotes()
}

// Events are lost while the websocket is closed
useIntervalFn(remotesStore.refreshRemotes, 5000, { immediateCallback: true })
</script>
