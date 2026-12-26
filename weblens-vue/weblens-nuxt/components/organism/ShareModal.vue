<template>
    <div
        :class="{
            'fullscreen-modal p-12 transition xl:p-48': true,
            'pointer-events-none opacity-0': !menuStore.isSharing,
        }"
    >
        <div
            ref="modal"
            :class="{
                'bg-background-primary flex h-full w-full flex-col gap-4 overflow-y-auto rounded border p-4': true,
            }"
            @click.stop
        >
            <div :class="{ 'flex items-center gap-1': true }">
                <h4>Share</h4>
                <FileIcon
                    :file="file"
                    :with-name="true"
                />
            </div>

            <Table
                :columns="['username', 'canDownload', 'canEdit', 'canDelete', 'unshare']"
                :rows="rows"
            />
            <UserSearch
                :class="{ 'min-w-10': true }"
                :exclude-fn="excludeFn"
                @select:user="addAccessor"
            />

            <span :class="{ 'text-text-secondary mt-4': true }">Public Share Settings</span>
            <Table
                :columns="['public', 'canViewFiles', 'canDownload', 'canEdit']"
                :rows="publicShareRows"
            />

            <div :class="{ 'mt-auto inline-flex w-full items-center gap-2': true }">
                <WeblensButton @click="doTimeline = !doTimeline">
                    <IconPhoto v-if="doTimeline" />
                    <IconFolder v-if="!doTimeline" />
                </WeblensButton>

                <CopyBox
                    :text="share?.ID() ? share?.GetLink(doTimeline) : undefined"
                    :class="{ grow: true }"
                />
            </div>

            <div :class="{ 'flex gap-2': true }">
                <WeblensButton
                    label="Revoke Share"
                    :flavor="'danger'"
                    :disabled="!share?.ID()"
                    @click.stop="deleteShare()"
                >
                    <IconUserOff />
                </WeblensButton>
                <WeblensButton
                    label="Done"
                    :class="{ 'ml-auto w-1/4': true }"
                    @click.stop="menuStore.setSharing(false)"
                />
            </div>
        </div>
    </div>
</template>

<script setup lang="ts">
import { IconFolder, IconLock, IconLockOpen, IconPhoto, IconUserOff } from '@tabler/icons-vue'
import WeblensButton from '../atom/WeblensButton.vue'
import type WeblensFile from '~/types/weblensFile'
import FileIcon from '../atom/FileIcon.vue'
import UserSearch from '../molecule/UserSearch.vue'
import CopyBox from '../molecule/CopyBox.vue'
import { onClickOutside } from '@vueuse/core'
import Table from '../atom/Table.vue'
import type { PermissionsParams, UserInfo } from '@ethanrous/weblens-api'
import { TableType, type TableColumn, type TableColumns, type TableRow } from '~/types/table'
import { UNAUTHENTICATED_USER_NAME } from '~/types/user'

const menuStore = useContextMenuStore()

const doTimeline = ref<boolean>(false)

const modal = ref<HTMLDivElement>()
onClickOutside(modal, () => {
    if (menuStore.isSharing) menuStore.setSharing(false)
})

const props = defineProps<{
    file: WeblensFile
}>()

const { data: share, refresh: refreshShare } = useAsyncData(
    'share-' + props.file.ID(),
    async () => {
        return await props.file.GetShare()
    },
    { deep: false, watch: [() => props.file.ID()] },
)

let lastChange: Promise<unknown> = Promise.resolve()

// Runs changes one at a time, so each one builds on the server's response to the previous one.
function queueChange(change: () => Promise<unknown>) {
    const result = lastChange.then(change).finally(() => refreshShare())
    lastChange = result.catch(() => {})

    return result
}

async function getOrCreateShare() {
    return (await props.file.GetShare()) ?? (await props.file.Share())
}

function permissionCell(username: string, permission: keyof PermissionsParams, disabled?: boolean): TableColumn {
    const permissions = share.value?.permissions[username]

    return {
        tableType: TableType.Checkbox,
        checked: permissions?.[permission] ?? false,
        // Edit includes download.
        disabled: disabled || (permission === 'canDownload' && permissions?.canEdit),
        onchanged: (checked: boolean) =>
            queueChange(async () =>
                share.value?.updateAccessorPerms(username, {
                    ...share.value.permissions[username],
                    [permission]: checked,
                }),
            ),
    }
}

const accessors = computed<TableColumns>(() => {
    if (!share.value) {
        return []
    }

    return share.value.accessors.map<Record<string, TableColumn>>((u) => ({
        username: {
            tableType: TableType.Text,
            text: u.username,
        },
        canDownload: permissionCell(u.username, 'canDownload'),
        canEdit: permissionCell(u.username, 'canEdit'),
        canDelete: permissionCell(u.username, 'canDelete'),
        unshare: {
            flavor: 'danger',
            tableType: TableType.Button,
            icon: IconUserOff,
            onClick: async () => {
                await queueChange(async () => share.value?.removeAccessor(u.username))
            },
        },
    }))
})

const rows = computed<TableRow[]>(() => {
    let rows: TableRow[] = [...accessors.value]
    if (rows.length === 0) {
        rows = [
            {
                sectionHeader: true,
                text: 'Not shared with anyone',
                icon: IconUserOff,
                className: 'text-text-tertiary',
            },
        ]
    }

    return rows
})

const publicShareRows = computed<TableRow[]>(() => {
    const isPublic = share.value?.IsPublic() ?? false

    return [
        {
            public: {
                tableType: TableType.Button,
                label: isPublic ? 'Public' : 'Private',
                type: isPublic ? 'default' : 'outline',
                icon: isPublic ? IconLockOpen : IconLock,
                onClick: async () => {
                    await queueChange(async () => (await getOrCreateShare()).toggleIsPublic())
                },
            },
            canViewFiles: permissionCell(UNAUTHENTICATED_USER_NAME, 'canView', !isPublic),
            canDownload: permissionCell(UNAUTHENTICATED_USER_NAME, 'canDownload', !isPublic),
            canEdit: permissionCell(UNAUTHENTICATED_USER_NAME, 'canEdit', !isPublic),
        },
    ]
})

async function addAccessor(user: UserInfo) {
    await queueChange(async () => (await getOrCreateShare()).addAccessor(user.username))
}

function excludeFn(u: UserInfo) {
    if (share.value?.accessors.map((u) => u.username).includes(u.username)) {
        return false
    }

    return true
}

async function deleteShare() {
    if (!share.value) {
        console.error('No share to delete')
        return
    }

    await queueChange(() => props.file.DeleteShare())
}
</script>
