import { test as base, expect, type Page, type TestInfo } from '@playwright/test'
import {
    APIKeysApiFactory,
    FilesApiFactory,
    FolderApiFactory,
    ShareApiFactory,
    UsersApiFactory,
} from '@ethanrous/weblens-api'
import axios from 'axios'
import { makeLogFile, showLogFile, startTestBackend, stopTestBackend, type TestBackend } from './backend-manager'
import fs from 'fs'
import path from 'path'

const NYC_OUTPUT_DIR = path.resolve(import.meta.dirname, '../../../_build/playwright/.nyc_output')

const DEFAULT_ADMIN_USERNAME = 'admin'
const DEFAULT_ADMIN_PASSWORD = 'adminadmin1'

type AdminAPI = Awaited<ReturnType<typeof adminAPI>>

type Fixtures = {
    initRole: string
    api: AdminAPI
    autoTestFixture: unknown
    testBackend: TestBackend
    login: unknown
    logPath: string
}

const test = base.extend<Fixtures>({
    // An empty role starts a server that is not set up
    initRole: ['core', { option: true }],

    testBackend: async ({ initRole }, use, testInfo) => {
        // Each attempt gets its own database, so a retry does not see the data of the one before it.
        const name = `${testInfo.retry}_${testInfo.title.replace(/\s+/g, '_')}`
        const backend = await startTestBackend(testInfo.parallelIndex, name, initRole)
        // await initializeServer(backend.baseURL)
        await use(backend)
        await stopTestBackend(backend)
    },

    baseURL: async ({ testBackend }, use) => {
        await use(testBackend.baseURL)
    },

    api: async ({ testBackend }, use) => {
        await use(await adminAPI(`${testBackend.baseURL}/api/v1`))
    },

    login: [
        async ({ page, baseURL }: { page: Page; baseURL: string }, use: () => Promise<void>) => {
            await page.goto(baseURL)
            await login(page)
            await use()
        },
        { box: true },
    ],

    autoTestFixture: [
        async (
            { page, testBackend }: { page: Page; testBackend: TestBackend },
            use: () => unknown,
            testInfo: TestInfo,
        ) => {
            const logFilePath = makeLogFile(testInfo.parallelIndex, 'browser-console', testInfo.title)

            page.on('console', (msg) => {
                fs.appendFileSync(
                    logFilePath,
                    `[${new Date().toISOString()}] [Browser ${msg.type().toUpperCase()}] ${msg.text()}\n`,
                )
            })

            await use()

            const coverage = await page.evaluate(() => (window as unknown as Record<string, unknown>).__coverage__)
            if (coverage) {
                fs.mkdirSync(NYC_OUTPUT_DIR, { recursive: true })
                fs.writeFileSync(
                    path.join(NYC_OUTPUT_DIR, `coverage-${testInfo.testId}.json`),
                    JSON.stringify(coverage),
                )
            }

            if (testInfo.status !== testInfo.expectedStatus) {
                console.warn(
                    `Test "${testInfo.title}" failed\nSee browser console logs at: ${showLogFile(logFilePath)}\nAnd backend logs at: ${showLogFile(testBackend.logPath)}\n`,
                )
            }
        },
        { auto: true },
    ],
})

// Signs in as the admin user without the browser.
async function adminAPI(basePath: string) {
    const { data: user, headers } = await UsersApiFactory(undefined, basePath).loginUser({
        username: DEFAULT_ADMIN_USERNAME,
        password: DEFAULT_ADMIN_PASSWORD,
    })
    const session = axios.create({ headers: { Cookie: headers['set-cookie'] } })

    return {
        user,
        files: FilesApiFactory(undefined, basePath, session),
        folders: FolderApiFactory(undefined, basePath, session),
        shares: ShareApiFactory(undefined, basePath, session),
        users: UsersApiFactory(undefined, basePath, session),
        keys: APIKeysApiFactory(undefined, basePath, session),
    }
}

async function login(
    page: import('@playwright/test').Page,
    username = DEFAULT_ADMIN_USERNAME,
    password = DEFAULT_ADMIN_PASSWORD,
) {
    await page.goto('/login')
    await page.getByPlaceholder('Username').fill(username)
    await page.getByPlaceholder('Password').fill(password)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await page.waitForURL('**/files/home')
    // Wait for the folder data to finish loading so activeFile is available
    await page.locator('h3').filter({ hasText: 'Home' }).waitFor({ state: 'visible' })
}

async function createFolder(page: import('@playwright/test').Page, name: string) {
    // Wait for the file browser to finish loading - either files are shown or the empty state
    await page.locator('#filebrowser-container').waitFor({ state: 'attached' })

    await page.getByRole('button', { name: 'New Folder' }).click()
    const nameInput = page.locator('.file-context-menu input')
    await expect(nameInput).toBeEnabled()
    await nameInput.fill(name)
    await nameInput.press('Enter')
    await expect(page.locator('[id^="file-card-"]').filter({ hasText: name })).toBeVisible()
    await expect(nameInput).not.toBeVisible()
}

async function uploadTestFile(page: import('@playwright/test').Page, name: string, content: string) {
    const fileChooserPromise = page.waitForEvent('filechooser')
    await page.getByRole('button', { name: 'Upload' }).click()
    const fileChooser = await fileChooserPromise
    await fileChooser.setFiles({
        name,
        mimeType: 'text/plain',
        buffer: Buffer.from(content),
    })
    await expect(page.locator('[id^="file-card-"]').filter({ hasText: name })).toBeVisible()
}

async function createUser(api: AdminAPI, username: string, password: string) {
    await api.users.createUser({ username, password, fullName: username, autoActivate: true })
}

// Creates a home folder that holds one text file, and returns the folder ID.
async function createFolderWithFile(api: AdminAPI, folderName: string, fileName: string) {
    const { data: folder } = await api.folders.createFolder({
        parentFolderID: api.user.homeID,
        newFolderName: folderName,
    })
    const { data: upload } = await api.files.startUpload({ rootFolderID: folder.id, chunkSize: 1 })
    const { data: added } = await api.files.addFilesToUpload(upload.uploadID!, {
        newFiles: [{ parentFolderID: folder.id, newFileName: fileName, fileSize: 1 }],
    })
    await api.files.uploadFileChunk(upload.uploadID!, added.fileIDs![0], 'bytes=0-0/1', new File(['x'], fileName))
    await api.files.getUploadResult(upload.uploadID!)

    return folder.id!
}

export {
    test,
    expect,
    adminAPI,
    login,
    createFolder,
    createFolderWithFile,
    uploadTestFile,
    createUser,
    DEFAULT_ADMIN_USERNAME,
    DEFAULT_ADMIN_PASSWORD,
}
