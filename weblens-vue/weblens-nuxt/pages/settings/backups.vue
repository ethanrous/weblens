<template>
    <div :class="{ 'flex flex-col gap-3': true }">
        <h3 :class="{ 'mb-1 border-b pb-2': true }">Backups</h3>

        <h4>Servers that this server backs up</h4>
        <BackupCard
            v-for="core in cores"
            :key="core.id"
            :remote="core"
        />

        <ServerForm
            v-model:address="address"
            v-model:secret="apiKey"
            title="Add a server"
            secret-name="API Key of the owner of that server"
            label="Add Server"
            @submit="addCore"
        />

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
import { useWeblensAPI } from '~/api/AllApi'
import Divider from '~/components/atom/Divider.vue'
import ServerForm from '~/components/molecule/ServerForm.vue'
import BackupCard from '~/components/organism/BackupCard.vue'
import useWebsocketStore from '~/stores/websocket'

const remotesStore = useRemotesStore()
const websocketStore = useWebsocketStore()

const cores = computed(() => remotesStore.remotes.filter((r) => r.role === TowerRole.CORE))
const backupServers = computed(() => remotesStore.remotes.filter((r) => r.role === TowerRole.BACKUP))

const address = ref('')
const apiKey = ref('')

async function addCore() {
    await useWeblensAPI().TowersAPI.createRemote({
        role: TowerRole.CORE,
        coreAddress: address.value.trim(),
        usingKey: apiKey.value.trim(),
    })

    address.value = ''
    apiKey.value = ''
    await remotesStore.refreshRemotes()
}

// Events tell about every later change, but they are lost while the websocket is closed
watch(
    () => websocketStore.status,
    async (status) => {
        if (status !== 'CONNECTING') await remotesStore.refreshRemotes()
    },
    { immediate: true },
)
</script>
