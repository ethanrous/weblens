<template>
    <div
        v-if="locationStore.inShareRoot && !filesStore.isSearching"
        :class="{ 'text-text-tertiary absolute flex h-full w-full items-center justify-center gap-1': true }"
    >
        <IconFileSad />
        <span :class="{ 'select-none': true }">No files shared with you</span>
    </div>

    <div
        v-else-if="locationStore.search !== ''"
        :class="{ 'text-text-tertiary absolute flex h-full w-full items-center justify-center gap-1': true }"
    >
        <IconSearch size="20" />
        <span :class="{ 'inline-flex justify-center gap-1 text-[16px] select-none': true }">
            No files found in
            <TagPill
                v-if="activeTag"
                :tag="activeTag"
            />
            <FileIcon
                v-else
                :file="filesStore.activeFile"
                with-name
            />
            {{ filesStore.searchRecursively ? 'or its subfolders' : '' }}
            matching
            {{ filesStore.searchWithRegex ? 'regex' : '' }}
            "<strong> {{ locationStore.search }} </strong>"
        </span>
    </div>

    <div
        v-else-if="filesStore.activeFile?.IsTrash()"
        :class="{ 'text-text-tertiary absolute flex h-full w-full items-center justify-center gap-1': true }"
    >
        <IconTrashX />
        <span :class="{ 'select-none': true }">Someone already took the trash out</span>
    </div>

    <div
        v-else
        :class="{ 'text-text-tertiary absolute flex h-full w-full flex-col items-center justify-center gap-2': true }"
    >
        <div class="flex items-center gap-1">
            <IconFileSad />
            <span
                v-if="locationStore.isViewingPast && filesStore.fileFetchError?.status === 404"
                :class="{ 'select-none': true }"
            >
                This folder didn't exist at the viewed time
            </span>
            <span
                v-else-if="locationStore.isViewingPast"
                :class="{ 'select-none': true }"
            >
                This folder was empty
            </span>

            <span
                v-else
                :class="{ 'select-none': true }"
            >
                This folder is empty
            </span>
        </div>

        <WeblensButton
            v-if="locationStore.isViewingPast && filesStore.fileFetchError?.status === 404"
            label="Go Back"
            type="outline"
            @click="$router.back()"
        >
            <IconArrowLeft size="16" />
        </WeblensButton>

        <WeblensButton
            v-if="filesStore.filterTagIDs.size > 0"
            label="Clear Filters"
            type="outline"
            @click="filesStore.setFilterTagIDs(new Set())"
        >
            <IconFilterOff size="16" />
        </WeblensButton>
    </div>
</template>

<script setup lang="ts">
import { IconArrowLeft, IconFileSad, IconFilterOff, IconSearch, IconTrashX } from '@tabler/icons-vue'
import useFilesStore from '~/stores/files'
import useTagsStore from '~/stores/tags'
import WeblensButton from '../atom/WeblensButton.vue'
import FileIcon from '../atom/FileIcon.vue'
import TagPill from '../atom/TagPill.vue'
import useLocationStore from '~/stores/location'

const filesStore = useFilesStore()
const locationStore = useLocationStore()
const tagsStore = useTagsStore()

const activeTag = computed(() => tagsStore.tags.get(locationStore.activeTagID))
</script>
