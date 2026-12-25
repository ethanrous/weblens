import { test, expect, uploadTestFile } from './fixtures'

/**
 * Tests for file history and time rewind functionality.
 *
 * These tests exercise:
 * - components/molecule/RewindIndicator.vue (rewind state display, close button)
 * - components/molecule/FileAction.vue (history action timestamps, friendlyActionName)
 * - stores/location.ts (viewTimestamp, isViewingPast, setViewTimestamp)
 * - util/relativeTime.ts (relativeTimeAgo with various time deltas)
 * - util/history.ts (friendlyActionName for fileCreate, fileMove)
 * - api/FileBrowserApi.ts (GetFolderHistory)
 */

test.describe('File History and Rewind', () => {
    test.beforeEach(async ({ login: _login }) => {})

    test('should show rewind indicator when navigating with rewindTo URL param', async ({ page }) => {
        // Set a past timestamp via URL to exercise RewindIndicator, relativeTimeAgo
        const pastDate = new Date(Date.now() - 60 * 60 * 1000) // 1 hour ago
        const rewindUrl = `/files/home?rewindTo=${pastDate.toISOString()}`
        await page.goto(rewindUrl)

        // The RewindIndicator should show "Rewound to"
        const rewindText = page.getByText('Rewound to')
        await expect(rewindText).toBeVisible()

        // Click X to clear the rewind (exercises setViewTimestamp(0))
        const closeBtn = page.locator('#rewind-indicator').locator('.tabler-icon-x')
        await closeBtn.click()
        // URL should no longer have rewindTo
        await page.waitForURL('**/files/home', { timeout: 5000 })
        expect(page.url()).not.toContain('rewindTo')
    })

    test('should show rewind with older timestamp for different time ranges', async ({ page }) => {
        // Test with a date 3 days ago (exercises "X days ago" path in relativeTimeAgo)
        const threeDaysAgo = new Date(Date.now() - 3 * 24 * 60 * 60 * 1000)
        const rewindUrl = `/files/home?rewindTo=${threeDaysAgo.toISOString()}`
        await page.goto(rewindUrl)

        const rewindText = page.getByText('Rewound to')
        await expect(rewindText).toBeVisible()

        // Clear rewind by navigating to home without query params
        await page.goto('/files/home')
    })

    test('should open history panel and click an action to trigger rewind', async ({ page }) => {
        await page.keyboard.press('Escape')

        // Open context menu on the Home heading to access Folder History
        await page.locator('h3').filter({ hasText: 'Home' }).click()

        await page.locator('#filebrowser-container').getByRole('button', { name: 'Folder History' }).click()

        // Click on an action row to trigger rewind
        await page.locator('.file-action-card').first().click()
        const rewindText = page.getByText('Rewound to')
        await expect(rewindText).toBeVisible()

        // Click X to clear rewind
        await page.locator('#rewind-indicator').locator('.tabler-icon-x').click()
        await expect(rewindText).toBeHidden()
    })

    test('should see history entries for file creation and move operations', async ({ page }) => {
        // Upload a file then trash it to create both "Created" and "Trashed" entries
        await uploadTestFile(page, 'history-test-file.txt', 'Test file for history entries')

        const fileCard = page.locator('[id^="file-card-"]').filter({ hasText: 'history-test-file.txt' })
        const contextMenu = page.locator('#file-context-menu')
        await fileCard.click({ button: 'right' })
        await contextMenu.getByRole('button', { name: 'Trash' }).click()

        // The menu closes when the move is complete, so the history entry exists
        await expect(contextMenu).toBeHidden()

        // Open folder history to see both creation and move entries
        await page.locator('h3').filter({ hasText: 'Home' }).click()
        await contextMenu.getByRole('button', { name: 'Folder History' }).click()

        const actions = page.locator('.file-action-card').filter({ hasText: 'history-test-file.txt' })
        await expect(actions.filter({ hasText: 'Created' })).toBeVisible()
        await expect(actions.filter({ hasText: 'Trashed' })).toBeVisible()
    })
})
