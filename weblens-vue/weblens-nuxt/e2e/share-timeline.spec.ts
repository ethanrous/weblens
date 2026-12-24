import { test, expect, createFolderWithFile, createUser, login } from './fixtures'

/**
 * Tests for timeline view in shared folders.
 *
 * These tests exercise:
 * - pages/files/share/[shareID]/[fileID].vue (shared folder content with timeline toggle)
 * - pages/files/share.vue (inShareRoot gating of NuxtPage vs FileScroller)
 * - stores/media.ts (fetchMoreMedia with shareID)
 * - stores/location.ts (isInTimeline, activeShare, inShareRoot in share context)
 * - components/organism/MediaTimeline.vue (timeline rendering in share context)
 * - routers/api/v1/api.go (media batch endpoint auth - GET /media requires share-based access)
 */

test.describe('Share Timeline', () => {
    test('should not show auth error when switching to timeline in a public share', async ({ page, api }) => {
        const fileID = await createFolderWithFile(api, 'ShareTimelineFolder', 'timeline-test.txt')
        const { data: share } = await api.shares.createFileShare({ fileID })
        await api.shares.updateFileShare(share.shareID!, { public: true })

        await page.goto(`/files/share/${share.shareID}`)

        // Wait for the shared folder to load
        await expect(page.locator('h3').filter({ hasText: 'ShareTimelineFolder' })).toBeVisible()

        // Verify we're unauthenticated - "Log In" button should be visible
        await expect(page.getByRole('button', { name: 'Log In' })).toBeVisible()

        // Switch to timeline mode using the timeline toggle button
        const timelineToggle = page.locator('.tabler-icon-photo')
        await timelineToggle.last().click()

        // Wait for the URL to include timeline=true
        await page.waitForURL('**?timeline=true')

        // The search placeholder should switch to "Search Media..." indicating timeline mode is active
        await expect(page.getByPlaceholder('Search Media...')).toBeVisible()

        const authError = page.getByText('not authenticated')
        const unknownError = page.getByRole('heading', { name: 'An unknown error occurred.' })
        const forbiddenError = page.getByRole('heading', { name: 'Access Forbidden' })

        // None of these error messages should be visible
        await expect(authError).not.toBeVisible()
        await expect(unknownError).not.toBeVisible()
        await expect(forbiddenError).not.toBeVisible()

        // Instead, the timeline should show either media content or the "No media found" empty state.
        // In the test environment with no processed media, we expect "No media found".
        await expect(page.getByRole('heading', { name: 'No media found' })).toBeVisible()
    })

    test('should show timeline instead of "No files shared with you" when switching to timeline in a shared folder', async ({
        page,
        api,
    }) => {
        await createUser(api, 'share_timeline_user', 'sharetimeline1')
        const fileID = await createFolderWithFile(api, 'SharedTimelineTest', 'share-timeline-file.txt')
        await api.shares.createFileShare({ fileID, users: ['share_timeline_user'] })

        await login(page, 'share_timeline_user', 'sharetimeline1')

        // Navigate to the "Shared" section via the sidebar
        await page.getByRole('button', { name: 'Shared' }).click()
        await page.waitForURL('**/files/share')

        // The shared folder should be listed
        const sharedFolderCard = page.locator('[id^="file-card-"]').filter({ hasText: 'SharedTimelineTest' })
        await expect(sharedFolderCard).toBeVisible()

        // Navigate into the shared folder (in-app navigation)
        await sharedFolderCard.dblclick()
        await expect(page.locator('h3').filter({ hasText: 'SharedTimelineTest' })).toBeVisible()

        // Verify the shared file is visible
        await expect(page.getByText('share-timeline-file.txt')).toBeVisible()

        // Switch to timeline mode
        const timelineToggle = page.locator('.tabler-icon-photo')
        await timelineToggle.last().click()

        // Wait for the URL to include timeline=true
        await page.waitForURL('**timeline=true')

        // The search placeholder should switch to "Search Media..." indicating timeline mode
        await expect(page.getByPlaceholder('Search Media...')).toBeVisible()

        const noSharedMsg = page.getByText('No files shared with you')
        await expect(noSharedMsg).not.toBeVisible()

        // The timeline should show either media content or the "No media found" empty state.
        await expect(page.getByRole('heading', { name: 'No media found' })).toBeVisible()
    })
})
