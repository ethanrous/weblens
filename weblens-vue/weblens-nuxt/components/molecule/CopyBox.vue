<template>
    <div
        :class="{
            'bg-card-background-primary/75 inline-flex h-10 shrink-0 cursor-text items-center gap-1 overflow-hidden rounded border transition': true,
            'select-all': text,
            'select-none': !text,
            'border-green-600': copied,
            'pl-2': !slots.default,
        }"
        @click.stop="text && copy(text)"
    >
        <div
            v-if="slots.default"
            :class="{
                'ml-1': true,
                'flex aspect-square h-12 max-h-full items-center justify-center border-r pr-1': slots.default,
            }"
        >
            <slot />
        </div>
        <span :class="{ 'block max-w-full min-w-0 truncate': true }">
            {{ text ?? '...' }}
        </span>
        <WeblensButton
            type="light"
            aria-label="Copy"
            :selected="false"
            :square-size="30"
            :disabled="!text"
            :class="{ 'mr-1 ml-auto shrink-0': true }"
        >
            <IconClipboard :size="20" />
        </WeblensButton>
    </div>
</template>

<script setup lang="ts">
import { IconClipboard } from '@tabler/icons-vue'
import { useClipboard } from '@vueuse/core'
import WeblensButton from '~/components/atom/WeblensButton.vue'
const slots = useSlots()

defineProps<{
    text?: string
}>()

// Browsers only have the clipboard API over https, the legacy way also works over http
const { copy, copied } = useClipboard({ legacy: true })
</script>
