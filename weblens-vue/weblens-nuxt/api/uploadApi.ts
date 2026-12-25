import type { AxiosProgressEvent } from 'axios'

import type { FileUploadMetadata, UploadInfo } from '~/types/uploadTypes'
import { useWeblensAPI } from './AllApi'
import type { NewFileParams } from '@ethanrous/weblens-api'

const MAX_RETRIES = 5
const MAX_CHUNK_BYTES = 25600000
const FIRST_CHUNK_BYTES = 1_000_000
const TARGET_CHUNK_MS = 10_000

type ChunkUploadContext = {
    soFar: number
    retriesRemaining: number
    chunkSize: number
}

async function pushChunkNew(
    serverUploadID: string,
    localUploadID: string,
    shareID: string,
    uploadMeta: FileUploadMetadata,
    chunkSize: number,
    chunkLowByte: number,
    chunkHighByte: number,
    remainingRetries: number,
): Promise<ChunkUploadContext> {
    if (useUploadStore().uploads.get(localUploadID)?.error) {
        throw new Error(`Upload ${localUploadID} cancelled. This shouldn't happen.`)
    }

    if (!uploadMeta.fileID) {
        throw new Error(`FileID falsy for upload: ${localUploadID}`)
    }

    const chunkBytes = chunkHighByte - chunkLowByte
    const startTime = performance.now()

    try {
        const res = await useWeblensAPI().FilesAPI.uploadFileChunk(
            serverUploadID,
            uploadMeta.fileID,
            `bytes=${chunkLowByte}-${Math.max(chunkHighByte - 1, 0)}/${uploadMeta.file.size}`,
            uploadMeta.file.slice(chunkLowByte, chunkHighByte) as File,
            shareID,
            {
                onUploadProgress: (e: AxiosProgressEvent) => {
                    useUploadStore().setUploadProgress(
                        localUploadID,
                        uploadMeta.fileID!,
                        chunkLowByte,
                        // The bytes that were sent include the form around the chunk.
                        Math.min(e.loaded, chunkBytes),
                    )
                },
            },
        )

        if (res.status !== 200) {
            throw new Error(
                `Failed to upload chunk starting at ${chunkLowByte} of ${uploadMeta.file.name}: ${res.status}`,
            )
        }

        useUploadStore().setUploadProgress(localUploadID, uploadMeta.fileID, chunkLowByte, chunkBytes)
        uploadMeta.finished = chunkHighByte === uploadMeta.file.size
    } catch (err) {
        if (useUploadStore().uploads.get(localUploadID)?.error) {
            throw new Error(`Upload ${localUploadID} cancelled. This shouldn't happen.`)
        }

        useUploadStore().setUploadProgress(localUploadID, uploadMeta.fileID, chunkLowByte, 0)

        if (remainingRetries === 0) {
            throw err
        }

        console.warn(
            `Retrying upload of ${uploadMeta.file.name} chunk starting at ${chunkLowByte} (${remainingRetries} retries remaining)`,
        )

        return {
            soFar: chunkLowByte,
            retriesRemaining: remainingRetries - 1,
            chunkSize: Math.round(chunkSize / 2),
        }
    }

    // The server can still fail to write a file after it has accepted all of its chunks.
    const upload = useUploadStore().uploads.get(localUploadID)
    if (upload && Object.values(upload.files).every((file) => file.finished)) {
        await useWeblensAPI().FilesAPI.getUploadResult(serverUploadID)
        useUploadStore().finishUpload(localUploadID)
    }

    return {
        soFar: chunkHighByte,
        retriesRemaining: Math.min(MAX_RETRIES, remainingRetries + 1),
        // A proxy can hold a chunk until it is complete, so a chunk must not take long to send.
        chunkSize: Math.min(
            Math.ceil(chunkSize * Math.min(3, TARGET_CHUNK_MS / (performance.now() - startTime))),
            MAX_CHUNK_BYTES,
        ),
    }
}

function queueChunksNew(
    uploadMeta: FileUploadMetadata,
    serverUploadID: string,
    localUploadID: string,
    shareID: string,
) {
    useUploadStore().uploadTaskQueue.addTask(localUploadID, async () => {
        let ctx: ChunkUploadContext = { soFar: 0, retriesRemaining: MAX_RETRIES, chunkSize: FIRST_CHUNK_BYTES }

        try {
            while (!uploadMeta.finished) {
                ctx = await pushChunkNew(
                    serverUploadID,
                    localUploadID,
                    shareID,
                    uploadMeta,
                    ctx.chunkSize,
                    ctx.soFar,
                    Math.min(ctx.soFar + ctx.chunkSize, uploadMeta.file.size),
                    ctx.retriesRemaining,
                )
            }
        } catch (err) {
            console.error(`Failed to upload chunk for ${uploadMeta.file.name}:`, err)
            useUploadStore().failUpload(localUploadID, err)
        }
    })
}

async function startServerUpload(rootFolderID: string, shareID: string): Promise<string> {
    const res = await useWeblensAPI().FilesAPI.startUpload(
        {
            rootFolderID: rootFolderID,
            chunkSize: 1, // TODO: remove this
        },
        shareID,
    )

    if (!res.data.uploadID) {
        throw new Error('Failed to start upload: no uploadID returned')
    }

    return res.data.uploadID
}

async function upload(filesMeta: FileUploadMetadata[], rootFolderID: string, shareID: string, localUploadID: string) {
    // A file that cannot be read fails here, before the server knows about the upload.
    await Promise.all(filesMeta.map(({ file }) => file.slice(0, 1).arrayBuffer()))

    const serverUploadID = await startServerUpload(rootFolderID, shareID)

    const newFiles: NewFileParams[] = filesMeta.map((v) => ({
        parentFolderID: v.parentID,
        newFileName: v.file.name,
        fileSize: v.file.size,
    }))

    const newFilesRes = await useWeblensAPI().FilesAPI.addFilesToUpload(serverUploadID, { newFiles: newFiles }, shareID)
    if (newFilesRes.status !== 201 || !newFilesRes.data.fileIDs) {
        throw new Error('Failed to add files to upload' + newFilesRes.statusText + JSON.stringify(newFilesRes.data))
    }

    if (newFilesRes.data.fileIDs.length !== newFiles.length) {
        throw new Error('Mismatched fileIDs length in upload')
    }

    for (const [index, meta] of filesMeta.entries()) {
        meta.fileID = newFilesRes.data.fileIDs[index]

        queueChunksNew(meta, serverUploadID, localUploadID, shareID)
    }

    useUploadStore().addFilesToUpload(localUploadID, ...filesMeta)
}

async function readAllFiles(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
    const allEntries: FileSystemEntry[] = []

    while (true) {
        const entries = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject))
        if (entries.length === 0) {
            return allEntries
        }

        allEntries.push(...entries)
    }
}

async function createFolder(parentFolderID: string, newFolderName: string, shareID: string): Promise<string> {
    const res = await useWeblensAPI().FoldersAPI.createFolder({ parentFolderID, newFolderName }, shareID)

    if (!res.data.id) {
        throw new Error('Failed to create folder: no folderID')
    }

    return res.data.id
}

async function addDir(
    fsEntry: FileSystemEntry,
    parentFolderID: string,
    shareID: string,
): Promise<FileUploadMetadata[]> {
    if (fsEntry.isDirectory) {
        const allEntries = await readAllFiles((fsEntry as FileSystemDirectoryEntry).createReader())
        const folderID = await createFolder(parentFolderID, fsEntry.name, shareID)

        return (
            await Promise.all(
                allEntries.map((entry) => {
                    return addDir(entry, folderID, shareID)
                }),
            )
        ).flat()
    } else if (fsEntry.name.startsWith('.')) {
        return []
    } else {
        const file = await new Promise<File>((resolve, reject) =>
            (fsEntry as FileSystemFileEntry).file(resolve, reject),
        )

        return [{ file, parentID: parentFolderID, chunks: {} }]
    }
}

// Adds an upload to the panel and sends its files as soon as the queue gets to it.
function queueUpload(
    name: string,
    type: UploadInfo['type'],
    getFiles: () => Promise<FileUploadMetadata[]>,
    rootFolderID: string,
    shareID: string,
) {
    const uploadStore = useUploadStore()
    const localUploadID = window.crypto.randomUUID()

    uploadStore.startUpload({ localUploadID, name, type })

    uploadStore.uploadTaskQueue.addTask(localUploadID, async () => {
        try {
            const files = await getFiles()

            if (files.length === 0) {
                if (type === 'file') {
                    throw new Error('Hidden files are not uploaded')
                }

                uploadStore.finishUpload(localUploadID)
                return
            }

            await upload(files, rootFolderID, shareID, localUploadID)
        } catch (err) {
            uploadStore.failUpload(localUploadID, err)
        }
    })
}

export function HandleDrop(items: DataTransferItemList, rootFolderID: string, shareID: string) {
    if (!items || items.length === 0) {
        console.error('No items to upload')
        return
    }

    const files = Array.from(items)
        .map((item) => item.webkitGetAsEntry())
        .filter((item) => item !== null)

    if (files.length === 0) {
        console.error('No valid files or directories to upload')
        return
    }

    // The server ends an upload when all of its files are complete, so each item gets its own.
    for (const file of files) {
        queueUpload(
            file.name,
            file.isDirectory ? 'folder' : 'file',
            () => addDir(file, rootFolderID, shareID),
            rootFolderID,
            shareID,
        )
    }
}

// Creates the folders that the files are in, and returns the files with the ID of their folder.
async function createParentFolders(
    files: File[],
    rootFolderID: string,
    shareID: string,
): Promise<FileUploadMetadata[]> {
    const folderIDs = new Map<string, string>()
    const uploads: FileUploadMetadata[] = []

    for (const file of files) {
        let parentID = rootFolderID
        let folderPath = ''

        for (const folderName of file.webkitRelativePath.split('/').slice(0, -1)) {
            folderPath += folderName + '/'
            parentID = folderIDs.get(folderPath) ?? (await createFolder(parentID, folderName, shareID))
            folderIDs.set(folderPath, parentID)
        }

        if (!file.name.startsWith('.')) {
            uploads.push({ file, parentID, chunks: {} })
        }
    }

    return uploads
}

export function HandleFileSelect(files: FileList, rootFolderID: string, shareID: string) {
    if (!files || files.length === 0) {
        console.error('No files selected for upload')
        return
    }

    const allFiles = Array.from(files)
    const folderName = allFiles[0]!.webkitRelativePath.split('/')[0]
    const items = folderName
        ? [{ name: folderName, type: 'folder' as const, files: allFiles }]
        : allFiles.map((file) => ({ name: file.name, type: 'file' as const, files: [file] }))

    for (const { name, type, files } of items) {
        queueUpload(name, type, () => createParentFolders(files, rootFolderID, shareID), rootFolderID, shareID)
    }
}
