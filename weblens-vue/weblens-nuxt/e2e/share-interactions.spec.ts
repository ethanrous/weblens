import { test, expect, createFolder, createUser } from './fixtures'

/**
 * Tests for share modal interactions.
 *
 * These tests exercise:
 * - components/organism/ShareModal.vue (toggle public/private, timeline only, accessor management)
 * - components/molecule/UserSearch.vue (search users, select user)
 * - components/molecule/CopyBox.vue (share link display)
 * - types/weblensShare.ts (createShare, toggleIsPublic, toggleTimelineOnly, addAccessor, updateAccessorPerms)
 * - api/AllApi.ts (share CRUD endpoints)
 */

test.describe('Share Modal Interactions', () => {
    test.beforeEach(async ({ page, login: _login }) => {
        await createFolder(page, 'ShareInteractionTest')

        const folderCard = page.locator('[id^="file-card-"]').filter({ hasText: 'ShareInteractionTest' })
        await folderCard.click({ button: 'right' })
        await page.locator('#filebrowser-container').getByRole('button', { name: 'Share' }).click()
        await expect(page.locator('.fullscreen-modal').locator('h4').filter({ hasText: 'Share' })).toBeVisible()
    })

    test('should open share modal and toggle public/private', async ({ page }) => {
        const shareModal = page.locator('.fullscreen-modal')

        // Toggle Public - creates a share on first toggle, so the CopyBox shows a share link
        await shareModal.getByRole('button', { name: 'Private' }).click()
        await expect(shareModal.getByText(/\/files\/share\//)).toBeVisible()

        // Toggle back to private
        await shareModal.getByRole('button', { name: 'Public' }).click()
        await expect(shareModal.getByRole('button', { name: 'Private' })).toBeVisible()

        await shareModal.getByRole('button', { name: 'Done' }).first().click()
    })

    test('should toggle timeline link mode in share modal', async ({ page }) => {
        const shareModal = page.locator('.fullscreen-modal')

        // Make the share public so a link is generated and CopyBox is non-empty.
        await shareModal.getByRole('button', { name: 'Private' }).click()

        // The timeline toggle sits in an inline-flex row alongside the CopyBox
        // (ShareModal.vue:40-50). The button contains an IconFolder or IconPhoto svg.
        const timelineBtn = shareModal
            .locator('button')
            .filter({
                has: page.locator('svg.tabler-icon-folder, svg.tabler-icon-photo'),
            })
            .first()
        await expect(timelineBtn).toBeVisible()

        // The CopyBox is the sibling of the timeline button in the same flex row.
        // It has bg-card-background-primary in its class, unlike the search input.
        const copyBox = timelineBtn.locator('xpath=following-sibling::*[1]')
        await expect(copyBox).toBeVisible()

        // Capture the share link in the default (non-timeline) state.
        await expect(copyBox).toContainText(/\/files\/share\//)
        const linkBefore = (await copyBox.textContent()) ?? ''
        expect(linkBefore).not.toMatch(/[?&]timeline=/)

        // Toggle on, link should now contain timeline=true.
        await timelineBtn.click()
        await expect(copyBox).toContainText(/timeline/, { timeout: 5000 })

        // Toggle off, link should drop the timeline parameter.
        await timelineBtn.click()
        await expect(copyBox).not.toContainText(/timeline/, { timeout: 5000 })

        await shareModal.getByRole('button', { name: 'Done' }).first().click()
    })

    test('should search for users in share modal', async ({ page, api }) => {
        await createUser(api, 'share_accessor', 'shareaccess1')
        const shareModal = page.locator('.fullscreen-modal')

        await shareModal.getByRole('textbox', { name: 'Find people...' }).fill('share_accessor')
        await shareModal.getByText('(share_accessor)').click()

        // Verify the accessor was added by checking for the table row
        const accessorRow = shareModal.getByRole('row').filter({ hasText: 'share_accessor' })
        await expect(accessorRow).toBeVisible()

        // Toggle a permission checkbox (exercises updateAccessorPerms).
        // WeblensCheckbox uses visibility:hidden on <input> - use force click.
        const checkbox = accessorRow.locator('input[type="checkbox"]').first()
        await checkbox.click({ force: true })
        await checkbox.click({ force: true })

        await shareModal.getByRole('button', { name: 'Done' }).first().click()
    })
})
