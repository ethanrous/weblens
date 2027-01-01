import { startTestBackend, stopTestBackend } from './backend-manager'
import { test, expect, adminAPI, createUser, login, DEFAULT_ADMIN_USERNAME } from './fixtures'

test.describe('Settings Page', () => {
    // Over http, browsers have the clipboard API only on localhost
    test.use({ baseURL: ({ testBackend }, use) => use(testBackend.baseURL.replace('localhost', '0.0.0.0')) })

    test.beforeEach(async ({ page, login: _login }) => {
        await page.waitForURL('**/files/home')
        await page.goto('/settings')
        await page.waitForURL('**/settings/account')
    })

    test('should display settings nav with all tabs', async ({ page }) => {
        // User info header
        await expect(page.locator('h3').filter({ hasText: 'Weblens Admin' })).toBeVisible()
        await expect(page.locator('h5').filter({ hasText: DEFAULT_ADMIN_USERNAME })).toBeVisible()

        // Navigation buttons
        await expect(page.getByRole('button', { name: 'Account' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Appearance' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Users' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Backups' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Developer' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Log Out' })).toBeVisible()

        // Admin divider (exact match to avoid matching "Weblens Admin" heading)
        await expect(page.getByText('Admin', { exact: true })).toBeVisible()
    })

    test('should change display name', async ({ page }) => {
        // The display name input has placeholder "Jonh Smith"
        const nameInput = page.getByPlaceholder('Jonh Smith')
        await expect(nameInput).toBeVisible()

        // Clear and type a new name
        await nameInput.clear()
        await nameInput.fill('Updated Admin')

        // Click Update Name button
        await page.getByRole('button', { name: 'Update Name' }).click()

        // Navigate away and back to verify persistence
        await page.getByRole('button', { name: 'Appearance' }).click()
        await page.waitForURL('**/settings/appearance')
        await page.getByRole('button', { name: 'Account' }).click()
        await page.waitForURL('**/settings/account')

        // The input should still show the updated name
        await expect(page.getByPlaceholder('Jonh Smith')).toHaveValue('Updated Admin')

        // Restore original name
        await nameInput.clear()
        await nameInput.fill('Weblens Admin')
        await page.getByRole('button', { name: 'Update Name' }).click()
    })

    test('should validate password change form', async ({ page }) => {
        const updatePasswordBtn = page.getByRole('button', { name: 'Update Password' })

        // Button should be disabled when fields are empty
        await expect(updatePasswordBtn).toBeDisabled()

        // Fill old password only - button should still be disabled
        await page.getByPlaceholder('Old Password').fill('adminadmin1')
        await expect(updatePasswordBtn).toBeDisabled()

        // Fill new password same as old - button should still be disabled
        await page.getByPlaceholder('New Password').fill('adminadmin1')
        await expect(updatePasswordBtn).toBeDisabled()

        // Fill different new password - button should now be enabled
        await page.getByPlaceholder('New Password').clear()
        await page.getByPlaceholder('New Password').fill('newpassword456')
        await expect(updatePasswordBtn).toBeEnabled()
    })

    test('should create and delete API key', async ({ page }) => {
        // Initially should show "No API Keys found."
        await expect(page.getByText('No API Keys found.')).toBeVisible()

        // Fill in API key name and create
        const nameInput = page.getByPlaceholder('API Key Name')
        await nameInput.fill('Test Key')
        await page.getByRole('button', { name: 'Create New API Key' }).click()

        // The key should appear in the list
        await expect(page.getByText('Test Key')).toBeVisible({ timeout: 15000 })
        await expect(page.getByText('No API Keys found.')).not.toBeVisible()

        // Copy the key
        const key = await page.getByText(/^\S+=$/).textContent()
        await page.getByRole('button', { name: 'Copy' }).press('Enter')
        await nameInput.clear()
        await nameInput.press('ControlOrMeta+v')
        await expect(nameInput).toHaveValue(key!)

        // Delete the API key - click the trash icon button next to it
        await page
            .locator('[data-flavor="danger"]')
            .filter({ has: page.locator('.tabler-icon-trash') })
            .first()
            .click()

        // Confirm dialog should appear
        await expect(page.getByText('Are you sure?')).toBeVisible()
        await page.getByRole('button', { name: 'Confirm' }).click()

        // Key should be removed
        await expect(page.getByText('No API Keys found.')).toBeVisible({ timeout: 15000 })
    })

    test('should toggle dark mode', async ({ page }) => {
        await page.getByRole('button', { name: 'Appearance' }).click()
        await page.waitForURL('**/settings/appearance')

        await expect(page.getByText('Appearance Settings')).toBeVisible()
        await expect(page.getByRole('heading', { name: 'Theme' })).toBeVisible()

        // Toggle the dark mode checkbox
        const checkbox = page.locator('input[type="checkbox"]')
        await expect(checkbox).toBeVisible()

        // Get the initial state and toggle
        const wasChecked = await checkbox.isChecked()
        await checkbox.click()

        // Verify the checkbox state changed
        if (wasChecked) {
            await expect(checkbox).not.toBeChecked()
        } else {
            await expect(checkbox).toBeChecked()
        }

        // Toggle back to restore original state
        await checkbox.click()
    })

    test('should navigate between settings tabs', async ({ page }) => {
        // Click Appearance
        await page.getByRole('button', { name: 'Appearance' }).click()
        await page.waitForURL('**/settings/appearance')
        await expect(page.getByText('Appearance Settings')).toBeVisible()

        // Click Users
        await page.getByRole('button', { name: 'Users' }).click()
        await page.waitForURL('**/settings/users')
        await expect(page.locator('h4').filter({ hasText: 'Users' }).first()).toBeVisible()

        // Click Developer
        await page.getByRole('button', { name: 'Developer' }).click()
        await page.waitForURL('**/settings/dev')
        await expect(page.getByRole('button', { name: 'Reindex All Files' })).toBeVisible()

        // Click Account
        await page.getByRole('button', { name: 'Account' }).click()
        await page.waitForURL('**/settings/account')
        await expect(page.locator('h3').filter({ hasText: 'Account' })).toBeVisible()
    })

    test('should create a new user', async ({ page }) => {
        await page.getByRole('button', { name: 'Users' }).click()
        await page.waitForURL('**/settings/users')

        // Fill in new user details
        await page.getByPlaceholder('Username').fill('test_user_e2e')
        await page.getByPlaceholder('Password').fill('testpass123')

        // Click Create User
        await page.getByRole('button', { name: 'Create User' }).click()

        // The new user should appear in the users table
        await expect(page.getByText('test_user_e2e')).toBeVisible({ timeout: 15000 })
    })

    test('should back up another server and restore it', async ({ page, testBackend, browser }, testInfo) => {
        test.slow()

        await page.getByRole('button', { name: 'Backups' }).click()
        await page.waitForURL('**/settings/backups')

        const add = async (address: string, key: string) => {
            await page.getByPlaceholder('Server Address').fill(address)
            await page.getByPlaceholder('API Key').fill(key)
            await page.getByRole('button', { name: 'Add Server' }).click()
        }

        const [core, newServer] = await Promise.all([
            startTestBackend(testInfo.parallelIndex + 100, `${testInfo.retry}_core_to_back_up`),
            startTestBackend(testInfo.parallelIndex + 200, `${testInfo.retry}_new_server`, ''),
        ])
        try {
            const api = await adminAPI(`${core.baseURL}/api/v1`)
            const { data: key } = await api.keys.createAPIKey({ name: 'backup' })

            const corePage = await browser.newPage({ baseURL: core.baseURL })
            await login(corePage)
            await corePage.goto('/settings/backups')

            await add(core.baseURL, key.token!)
            await expect(page.getByText('Connected')).toBeVisible()
            await expect(page.getByText(/\d+ sec\. ago/)).toBeVisible()
            await expect(page.getByText(core.baseURL)).toBeVisible()
            await expect(page.getByText(testBackend.baseURL)).not.toBeVisible()

            // The core shows the backup too
            await expect(corePage.getByText('Connected')).toBeVisible()
            await expect(corePage.getByText(/\d+ sec\. ago/)).toBeVisible()

            // The core is lost, and a new server takes its place
            await expect(page.getByRole('button', { name: 'Restore' })).toHaveCount(0)
            await stopTestBackend(core)
            await expect(page.getByText('Offline')).toBeVisible()

            const newPage = await browser.newPage({ baseURL: newServer.baseURL })
            await newPage.goto('/')
            await newPage.getByRole('button', { name: 'Restore from a backup' }).click()
            await newPage.getByRole('button', { name: 'Back' }).click()
            await expect(newPage.getByPlaceholder('Server Name')).toBeVisible()
            await newPage.getByRole('button', { name: 'Restore from a backup' }).click()
            await newPage.getByRole('button', { name: 'Start restore' }).click()
            const code = await newPage.getByText(/^[A-Z2-7]{26,}$/).textContent()

            // The new server shows the progress that the backup server sends
            const sender = new WebSocket(`${newServer.baseURL.replace('http', 'ws')}/api/v1/ws/restore`, {
                headers: { Authorization: `Bearer ${code}` },
            } as never)
            await new Promise((resolve) => sender.addEventListener('open', resolve))
            const send = (eventTag: string, error?: string) =>
                sender.send(
                    JSON.stringify({ eventTag, content: { totalBytesCopied: 1000, totalBytesToCopy: 2000, error } }),
                )

            send('restoreProgress')
            await expect(newPage.getByText('1.0kB of 2.0kB')).toBeVisible()
            await expect(newPage.getByText(code!)).not.toBeVisible()
            send('restoreFailed', 'disk full')
            await expect(newPage.getByText('disk full')).toBeVisible()
            await expect(newPage.getByText(code!)).toBeVisible()

            // The backup server is gone in the middle of a restore
            send('restoreProgress')
            await expect(newPage.getByText(code!)).not.toBeVisible()
            sender.close()
            await expect(newPage.getByText(code!)).toBeVisible()

            await newPage.reload()
            await expect(newPage.getByText('only shown once')).toBeVisible()

            const restore = async (address: string, code: string) => {
                await page.getByRole('button', { name: /^Restore/ }).click()
                await page.getByPlaceholder('Server Address').first().fill(address)
                await page.getByPlaceholder('Code').fill(code)
                await page.getByRole('button', { name: 'Start restore' }).click()
            }

            await page.getByRole('button', { name: 'Backup Now' }).click()
            await expect(page.getByText('The last backup failed')).toBeVisible()
            await restore('http://localhost:1', 'code')
            await expect(page.getByText('The last restore failed')).toBeVisible()
            await restore(newServer.baseURL, code!)
            await expect(page.getByText(/The restore that started .* is complete/)).toBeVisible()
            await page.reload()
            await expect(page.getByText(/The restore that started .* is complete/)).toBeVisible()
            await expect(page.getByText(newServer.baseURL)).toBeVisible()

            await newPage.waitForURL('**/login')
            await login(newPage)

            await page
                .locator('[data-flavor="danger"]')
                .filter({ has: page.locator('.tabler-icon-trash') })
                .click()
            await page.getByRole('button', { name: 'Confirm' }).click()
            await expect(page.getByText(newServer.baseURL)).not.toBeVisible()
        } finally {
            await stopTestBackend(core)
            await stopTestBackend(newServer)
        }
    })

    test('should show admin pages only to users who may use them', async ({ page, api }) => {
        await createUser(api, 'basic_user', 'testpass123')
        await createUser(api, 'admin_user', 'testpass123')
        await api.users.setUserAdmin('admin_user', true)

        for (const [username, shown, hidden] of [
            ['basic_user', [], ['Users', 'Backups', 'Developer']],
            ['admin_user', ['Users', 'Developer'], ['Backups']],
        ] as [string, string[], string[]][]) {
            await page.getByRole('button', { name: 'Log Out' }).click()
            await page.waitForURL('**/login')
            await login(page, username, 'testpass123')
            await page.goto('/settings/backups')
            await page.waitForURL('**/settings/account')

            for (const name of shown) await expect(page.getByRole('button', { name })).toBeVisible()
            for (const name of hidden) await expect(page.getByRole('button', { name })).toHaveCount(0)
        }
    })

    test('should display developer page controls', async ({ page }) => {
        await page.getByRole('button', { name: 'Developer' }).click()
        await page.waitForURL('**/settings/dev')

        // Verify all expected buttons are visible
        await expect(page.getByRole('button', { name: 'Reindex All Files' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Enable Trace Logging' })).toBeVisible()
        await expect(
            page
                .getByRole('button', { name: 'Enable Embedding' })
                .or(page.getByRole('button', { name: 'Disable Embedding' })),
        ).toBeVisible()

        // Danger zone buttons
        await expect(page.getByRole('button', { name: 'Drop All Embeddings' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Clean Media' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'Flush Cache' })).toBeVisible()

        // Task table should show empty state (gantt is the default view; toggle to the table)
        await page.getByRole('button', { name: 'Table' }).click()
        await expect(page.getByText('No running tasks')).toBeVisible()
    })

    test('should log out in all tabs', async ({ page, context }) => {
        const otherTab = await context.newPage()
        await otherTab.goto('/settings/backups')
        await expect(otherTab.getByPlaceholder('Server Address')).toBeVisible()

        await page.getByRole('button', { name: 'Log Out' }).click()

        // Should redirect to login page
        await page.waitForURL('**/login')
        await expect(page).toHaveURL(/\/login$/)
        await otherTab.waitForURL('**/login')
    })
})
