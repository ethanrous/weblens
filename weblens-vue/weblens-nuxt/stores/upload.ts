import type { AxiosError } from 'axios'
import { defineStore } from 'pinia'
import TaskQueue from '~/types/promiseQueue'
import { recomputeSoFar, type FileUploadMetadata, type UploadInfo, addRate } from '~/types/uploadTypes'
import { WLError } from '~/types/wlError'

const MAX_UPLOAD_CHUNK_SIZE_BYTES: number = 25600000
const MAX_CONCURRENT_UPLOAD_COUNT = 2

export const useUploadStore = defineStore('upload', () => {
    const uploads = shallowRef<Map<string, UploadInfo>>(new Map())
    const uploadTaskQueue = shallowRef(new TaskQueue(MAX_CONCURRENT_UPLOAD_COUNT))

    const uploadChunkSize = ref<number>(MAX_UPLOAD_CHUNK_SIZE_BYTES)

    function startUpload(upload: Partial<UploadInfo>): UploadInfo {
        if (!upload.name || !upload.type) {
            throw new Error('Upload must have name and type')
        }

        upload.status = 'pending'
        upload.startTime = Date.now()
        upload.progressPercent = 0
        upload.totalSize = 0

        uploads.value.set(upload.localUploadID!, upload as UploadInfo)

        triggerRef(uploads) // Trigger reactivity

        return upload as UploadInfo
    }

    function setServerUpload(localUploadID: string, serverUploadID: string) {
        const upload = uploads.value.get(localUploadID)
        if (!upload) {
            throw new Error(`Upload with local ID ${localUploadID} not found`)
        }

        upload.serverUploadID = serverUploadID

        uploads.value.set(localUploadID, upload)
        triggerRef(uploads) // Trigger reactivity
    }

    function addFilesToUpload(uploadID: string, ...files: FileUploadMetadata[]) {
        const upload = uploads.value.get(uploadID)

        if (!upload) {
            console.warn(`Upload with ID ${uploadID} not found for adding files`)
            return
        }

        if (!upload.files) {
            upload.files = {}
        }

        files.forEach((file) => {
            if (!file.fileID) {
                throw new Error('File does not have a fileID starting upload, but one was expected')
            }

            upload.files[file.fileID] = file
            upload.totalSize += file.file.size
        })

        uploads.value.set(uploadID, upload)
        triggerRef(uploads) // Trigger reactivity
    }

    function setUploadProgress(uploadID: string, fileID: string, chunkKey: number, uploadedSoFar: number) {
        const upload = uploads.value.get(uploadID)

        if (upload) {
            upload.files[fileID]!.chunks[chunkKey] = uploadedSoFar

            if (upload.status === 'pending') {
                upload.status = 'uploading'
            }

            recomputeSoFar(upload)
            addRate(upload)

            triggerRef(uploads) // Trigger reactivity
        } else {
            console.warn(`Upload with ID ${uploadID} not found for progress update`)
        }
    }

    function clearUploads() {
        for (const upload of uploads.value.values()) {
            if (upload.status === 'completed' || upload.status === 'failed') {
                uploads.value.delete(upload.localUploadID!)
            }
        }

        triggerRef(uploads) // Trigger reactivity
    }

    function finishUpload(uploadID: string) {
        const upload = uploads.value.get(uploadID)
        if (upload) {
            uploads.value.set(uploadID, { ...upload, status: 'completed', progressPercent: 100, endTime: Date.now() })
            triggerRef(uploads) // Trigger reactivity
        }
    }

    function failUpload(uploadID: string, error: unknown) {
        console.error('Failing upload', uploadID, 'because', error)
        const upload = uploads.value.get(uploadID)
        if (upload) {
            // The first error is the reason, later ones only follow from it.
            const reason = upload.error ?? Error(new WLError(error as AxiosError).message ?? String(error))
            uploads.value.set(uploadID, { ...upload, status: 'failed', error: reason })
            triggerRef(uploads) // Trigger reactivity
        } else {
            console.warn(`Upload with ID ${uploadID} not found for failure update`)
        }
    }

    return {
        uploads,
        uploadTaskQueue,
        uploadChunkSize,

        startUpload,
        setServerUpload,
        setUploadProgress,
        addFilesToUpload,
        clearUploads,

        finishUpload,
        failUpload,
    }
})
