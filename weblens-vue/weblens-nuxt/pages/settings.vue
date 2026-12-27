<template>
    <div
        v-if="userStore.user.isLoggedIn.get({ default: false })"
        :class="{ 'flex h-screen min-w-0 flex-1 justify-center': true }"
    >
        <div :class="{ 'flex h-full w-[20%] flex-col gap-2 border p-4': true }">
            <div :class="{ 'mb-2 border-b pb-2': true }">
                <h3 :class="{ 'truncate leading-tight': true }">{{ userStore.user.fullName }}</h3>
                <h5 :class="{ 'text-text-secondary truncate': true }">{{ userStore.user.username }}</h5>
            </div>

            <template
                v-for="page in pages"
                :key="page.name"
            >
                <Divider
                    v-if="page.name === 'users'"
                    label="Admin"
                    label-justify="left"
                />

                <WeblensButton
                    :label="page.label"
                    fill-width
                    allow-collapse
                    @click="navigateTo(`/settings/${page.name}`)"
                >
                    <component :is="page.icon" />
                </WeblensButton>
            </template>

            <WeblensButton
                label="Log Out"
                fill-width
                allow-collapse
                :class="{ 'mt-auto': true }"
                flavor="danger"
                @click="userStore.logout"
            >
                <IconLogout />
            </WeblensButton>
        </div>

        <div :class="{ 'h-full w-full min-w-0 overflow-scroll p-4': true }">
            <NuxtPage />
        </div>
    </div>
</template>

<script setup lang="ts">
import { IconBrush, IconCloudUpload, IconCode, IconLogout, IconUser, IconUsers } from '@tabler/icons-vue'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import Divider from '~/components/atom/Divider.vue'
import { UserPermissions } from '~/types/user'

const userStore = useUserStore()
const route = useRoute()

const pages = computed(() =>
    [
        { name: 'account', label: 'Account', icon: IconUser, permission: UserPermissions.BASIC },
        { name: 'appearance', label: 'Appearance', icon: IconBrush, permission: UserPermissions.BASIC },
        { name: 'users', label: 'Users', icon: IconUsers, permission: UserPermissions.ADMIN },
        { name: 'backups', label: 'Backups', icon: IconCloudUpload, permission: UserPermissions.OWNER },
        { name: 'dev', label: 'Developer', icon: IconCode, permission: UserPermissions.ADMIN },
    ].filter((page) => userStore.user.permissionLevel >= page.permission),
)

watchEffect(() => {
    const routeName = String(route.name)

    // The location store handles users who are not logged in
    if (!userStore.loggedIn || !routeName.startsWith('settings')) return

    if (!pages.value.some((page) => routeName === `settings-${page.name}`)) {
        navigateTo({ path: '/settings/account', replace: true })
    }
})
</script>
