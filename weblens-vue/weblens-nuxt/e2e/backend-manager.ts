import { spawn, type ChildProcess } from 'child_process'
import fs from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import { test } from '@playwright/test'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(__dirname, '../../..')
const BUILD_DIR = path.join(REPO_ROOT, '_build')
const PW_DIR = path.join(BUILD_DIR, 'playwright')
const LOG_DIR = path.join(BUILD_DIR, 'logs', 'playwright')

const VERBOSE = Boolean(process.env.WEBLENS_VERBOSE)

const MONGO_PORT = process.env.PW_MONGO_PORT || 27020

export function showLogFile(logFile: string): string {
    return '_build' + logFile.split('_build')[1]
}

export function makeLogFile(
    workerIndex: number,
    logClass: string,
    name: string,
    opts?: { noCreate?: boolean },
): string {
    const filename = `${logClass}-${name.replaceAll(/[^a-zA-Z0-9_-]/g, '_')}-retry${test.info().retry}.log`

    const dateString = new Date(Number(process.env.WEBLENS_PLAYWRIGHT_TEST_START_TIME))
        .toISOString()
        .replace('T', '_')
        .replace(/:/g, '-')
        .split('.')[0]

    const logPath = path.join(LOG_DIR, `pw-test-${dateString}`, filename)
    fs.mkdirSync(path.dirname(logPath), { recursive: true, mode: 0o777 })
    // Clear existing log
    if (!opts?.noCreate) {
        if (VERBOSE) console.debug(`[worker-${workerIndex}] Creating log file at ${showLogFile(logPath)}...`)
        fs.closeSync(fs.openSync(logPath, 'w', 0o777))
    }

    return logPath
}

export interface TestBackend {
    baseURL: string
    port: number
    dbName: string
    workerIndex: number
    process: ChildProcess
    logPath: string
}

// The backend picks its own port, and logs it once it is ready for requests.
async function waitForPort(logPath: string, pid: number, timeoutMs: number): Promise<number> {
    const start = Date.now()
    while (Date.now() - start < timeoutMs) {
        const port = fs.readFileSync(logPath, 'utf8').match(/Starting Weblens router at \S+:(\d+)\D/)?.[1]
        if (port) return Number(port)

        if (!isProcessRunning(pid)) {
            throw new Error(`Backend process (PID ${pid}) died during startup. Check logs at ${showLogFile(logPath)}`)
        }
        await sleep(100)
    }

    throw new Error(`Backend did not start within ${timeoutMs}ms. Check logs at ${showLogFile(logPath)}`)
}

function sleep(ms: number): Promise<void> {
    return new Promise((resolve) => setTimeout(resolve, ms))
}

function isProcessRunning(pid: number): boolean {
    try {
        process.kill(pid, 0)
        return true
    } catch {
        return false
    }
}

export async function startTestBackend(
    workerIndex: number,
    testName: string,
    initRole: string = 'core',
): Promise<TestBackend> {
    const dbName = `pw-${testName.replaceAll(/[^a-zA-Z0-9_-]/g, '_')}`.slice(0, 63) // MongoDB database names have a max length of 64

    // Fresh filesystem per test
    const fsDir = path.join(PW_DIR, 'fs', `worker-${workerIndex}`)
    if (fs.existsSync(fsDir)) {
        fs.rmSync(fsDir, { recursive: true })
    }
    fs.mkdirSync(path.join(fsDir, 'data'), { recursive: true })
    fs.mkdirSync(path.join(fsDir, 'cache'), { recursive: true })

    // Validate build artifacts
    const binaryPath = path.join(BUILD_DIR, 'bin', 'weblens_debug')
    if (!fs.existsSync(binaryPath)) {
        throw new Error(`Backend binary not found at ${binaryPath}. Run ./scripts/test-playwright.bash to build it.`)
    }

    const uiPath = path.join(REPO_ROOT, 'weblens-vue', 'weblens-nuxt', '.output', 'public')
    if (!fs.existsSync(uiPath)) {
        throw new Error(`Frontend build not found at ${uiPath}. Run ./scripts/test-playwright.bash to build it.`)
    }

    const logPath = makeLogFile(workerIndex, 'backend', dbName)

    const logStream = fs.createWriteStream(logPath)

    // Spawn the binary directly (mongo is already running from worker fixture)
    const mongoUri = `mongodb://127.0.0.1:${MONGO_PORT}/?directConnection=true`
    const child = spawn(binaryPath, [], {
        cwd: REPO_ROOT,
        env: {
            ...process.env,
            WEBLENS_PORT: '0',
            WEBLENS_MONGODB_URI: mongoUri,
            WEBLENS_MONGODB_NAME: dbName,
            WEBLENS_DATA_PATH: path.join(fsDir, 'data'),
            WEBLENS_CACHE_PATH: path.join(fsDir, 'cache'),
            WEBLENS_UI_PATH: uiPath,
            WEBLENS_LOG_LEVEL: 'trace',
            WEBLENS_LOG_FORMAT: 'dev',
            WEBLENS_DO_CACHE: 'false',
            WEBLENS_DO_PROFILING: 'false',
            // With 'core', the server starts with a default admin user
            WEBLENS_INIT_ROLE: initRole,
            // Use low bcrypt cost for faster tests, not to be used in production!
            WEBLENS_USE_DANGEROUSLY_INSECURE_PASSWORD_HASHING: 'true',
        },
        stdio: ['ignore', 'pipe', 'pipe'],
        detached: true,
    })

    child.stdout?.pipe(logStream)
    child.stderr?.pipe(logStream)
    child.unref()

    if (!child.pid) {
        throw new Error(`[worker-${workerIndex}] Failed to spawn backend process`)
    }

    const start = Date.now()
    const port = await waitForPort(logPath, child.pid, 25_000)

    if (VERBOSE)
        console.debug(
            `Backend for test ${testName} with PID ${child.pid} on port :${port} is healthy after ${Date.now() - start}ms - logs at ${logPath}`,
        )

    return { baseURL: `http://localhost:${port}`, port, dbName, workerIndex, process: child, logPath }
}

export async function stopTestBackend(backend: TestBackend): Promise<void> {
    const { workerIndex } = backend
    const pid = backend.process.pid

    if (pid) {
        try {
            process.kill(pid, 'SIGTERM')
        } catch {
            if (VERBOSE) console.debug(`[worker-${workerIndex}] Process already exited`)
            return
        }

        // Wait up to 5s for graceful shutdown
        for (let i = 0; i < 50; i++) {
            await sleep(100)
            if (!isProcessRunning(pid)) {
                return
            }
        }

        // Force kill if still running
        if (VERBOSE) console.debug(`[worker-${workerIndex}] Backend did not exit in time, sending SIGKILL...`)
        try {
            process.kill(pid, 'SIGKILL')
        } catch {
            // Already exited
        }

        // Wait briefly for the OS to reclaim the process and release its port
        for (let i = 0; i < 10; i++) {
            await sleep(100)
            if (!isProcessRunning(pid)) {
                return
            }
        }
    }
}
