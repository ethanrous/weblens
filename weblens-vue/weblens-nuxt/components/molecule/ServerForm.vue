<template>
    <form :class="{ 'flex w-110 max-w-full flex-col gap-2 rounded border p-4': true }">
        <span>{{ title }}</span>
        <WeblensInput
            v-model:value="address"
            placeholder="Server Address, e.g. https://weblens.example.com"
        />
        <WeblensInput
            v-model:value="secret"
            :placeholder="secretName"
            password
            @submit="submit"
        />
        <slot />
        <WeblensButton
            :label="label"
            fill-width
            center-content
            :disabled="!canSubmit"
            @click="submit"
        >
            <IconServer />
        </WeblensButton>
        <span
            v-if="error"
            :class="{ 'text-danger wrap-anywhere': true }"
        >
            {{ error }}
        </span>
    </form>
</template>

<script setup lang="ts">
import { IconServer } from '@tabler/icons-vue'
import type { AxiosError } from 'axios'
import WeblensButton from '~/components/atom/WeblensButton.vue'
import WeblensInput from '~/components/atom/WeblensInput.vue'
import { WLError } from '~/types/wlError'

const { onSubmit } = defineProps<{
    title: string
    label: string
    secretName: string
    onSubmit: () => Promise<void>
}>()

const address = defineModel<string>('address', { required: true })
const secret = defineModel<string>('secret', { required: true })
const error = ref<string>()

const canSubmit = computed(() => address.value && secret.value)

async function submit() {
    if (!canSubmit.value) return

    error.value = undefined
    await onSubmit().catch((err: AxiosError) => {
        error.value = new WLError(err).message ?? 'The request failed.'
    })
}
</script>
