<template>
    <div>
        <div :class="{ 'text-text-secondary mb-2 flex justify-between text-sm': true }">
            <span v-if="backup.bytesCopied === backup.bytesTotal">{{ label }}</span>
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
</template>

<script setup lang="ts">
import { useTimestamp } from '@vueuse/core'
import ProgressSquare from '~/components/atom/ProgressSquare.vue'
import type { Backup } from '~/types/backupTypes'
import { humanBytesStr, humanDuration } from '~/util/humanBytes'

// The label says what happens before and after the files are copied
const { backup } = defineProps<{ backup: Backup; label: string }>()

const now = useTimestamp({ interval: 1000 })

const bytesPerSecond = computed(() =>
    Math.round((backup.bytesCopied * 1000) / Math.max(now.value - backup.startTime, 1000)),
)
</script>
