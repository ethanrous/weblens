import type { AxiosProgressEvent } from 'axios'

import type { FileUploadMetadata } from '~/types/uploadTypes'
import { useWeblensAPI } from './AllApi'
import type { NewFileParams } from '@ethanrous/weblens-api'

const MAX_RETRIES = 5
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
            useUploadStore().uploadChunkSize,
        ),
    }
}

function queueChunksNew(
    uploadMeta: FileUploadMetadata,
    serverUploadID: string,
    localUploadID: string,
    shareID: string,
) {
    useUploadStore().uploadTaskQueue.runWithNext<ChunkUploadContext>({
        groupID: localUploadID,
        getNext: (ctx) => {
            if (uploadMeta.finished) {
                return
            }

            const chunkSize = ctx.chunkSize
            const chunkHighByte =
                ctx.soFar + chunkSize >= uploadMeta.file.size ? uploadMeta.file.size : ctx.soFar + chunkSize

            return async () => {
                return pushChunkNew(
                    serverUploadID,
                    localUploadID,
                    shareID,
                    uploadMeta,
                    chunkSize,
                    ctx.soFar,
                    chunkHighByte,
                    ctx.retriesRemaining,
                )
            }
        },
        initCtx: {
            soFar: 0,
            retriesRemaining: MAX_RETRIES,
            chunkSize: FIRST_CHUNK_BYTES,
        },
        onFailure: (err) => {
            console.error(`Failed to upload chunk for ${uploadMeta.file.name}:`, err)
            useUploadStore().failUpload(localUploadID, err)
        },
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

async function upload(
    filesMeta: FileUploadMetadata[],
    isPublic: boolean,
    rootFolderID: string,
    shareID: string,
    localUploadID: string,
) {
    if (isPublic && !shareID) {
        throw new Error('Cannot do public upload without shareID')
    }

    filesMeta = filesMeta.filter((meta) => !meta.file.name.startsWith('.'))

    // A file that cannot be read fails here, before the server knows about the upload.
    await Promise.all(filesMeta.map(({ file }) => file.slice(0, 1).arrayBuffer()))

    const serverUploadID = await startServerUpload(rootFolderID, shareID)
    useUploadStore().setServerUpload(localUploadID, serverUploadID)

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
    rootFolderID: string,
    isPublic: boolean,
    shareID: string,
): Promise<FileUploadMetadata[]> {
    if (fsEntry.isDirectory) {
        const allEntries = await readAllFiles((fsEntry as FileSystemDirectoryEntry).createReader())
        const folderID = await createFolder(parentFolderID, fsEntry.name, shareID)

        return (
            await Promise.all(
                allEntries.map((entry) => {
                    return addDir(entry, folderID, rootFolderID, isPublic, shareID)
                }),
            )
        ).flat()
    } else {
        if (fsEntry.name.startsWith('.')) {
            return []
        }
        const e: FileUploadMetadata = {
            file: await new Promise<File>((resolve, reject) => (fsEntry as FileSystemFileEntry).file(resolve, reject)),
            uploadID: '',
            parentID: parentFolderID,
            chunks: {},
            isTopLevel: parentFolderID === rootFolderID,
        }
        return [e]
    }
}

export async function HandleDrop(
    items: DataTransferItemList,
    rootFolderID: string,
    isPublic: boolean,
    shareID: string,
) {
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

    const uploads = files.map((file) => {
        const localUploadID = window.crypto.randomUUID()

        return useUploadStore().startUpload({
            localUploadID: localUploadID,
            name: file.name,
            type: file.isDirectory ? 'folder' : 'file',
        })
    })

    // The server ends an upload when all of its files are complete, so each item gets its own.
    for (const [index, file] of files.entries()) {
        const { localUploadID } = uploads[index]!

        await useUploadStore().uploadTaskQueue.addTask(localUploadID, async () => {
            try {
                const uploadFiles = await addDir(file, rootFolderID, rootFolderID, isPublic, shareID)

                if (uploadFiles.length === 0) {
                    if (!file.isDirectory) {
                        throw new Error('Hidden files are not uploaded')
                    }

                    useUploadStore().finishUpload(localUploadID)
                    return
                }

                await upload(uploadFiles, isPublic, rootFolderID, shareID, localUploadID)
            } catch (err) {
                useUploadStore().failUpload(localUploadID, err)
            }
        })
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

        uploads.push({
            file: file,
            parentID: parentID,
            chunks: {},
            isTopLevel: parentID === rootFolderID,
            uploadID: '',
        })
    }

    return uploads
}

export async function HandleFileSelect(files: FileList, rootFolderID: string, isPublic: boolean, shareID: string) {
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
        const localUploadID = window.crypto.randomUUID()

        useUploadStore().startUpload({ localUploadID, name, type })

        await useUploadStore().uploadTaskQueue.addTask(localUploadID, async () => {
            try {
                const uploads = await createParentFolders(files, rootFolderID, shareID)

                await upload(uploads, isPublic, rootFolderID, shareID, localUploadID)
            } catch (err) {
                useUploadStore().failUpload(localUploadID, err)
            }
        })
    }
}

export default upload
