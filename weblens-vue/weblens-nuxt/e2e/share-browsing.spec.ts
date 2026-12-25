import { test, expect, createFolder, createFolderWithFile, createUser, login } from './fixtures'

/**
 * Tests for browsing shared files via share links.
 *
 * These tests exercise:
 * - pages/files/share.vue (share root with inShareRoot display)
 * - pages/files/share/[shareID]/[fileID].vue (shared folder content)
 * - types/weblensShare.ts (share creation, GetLink, toggleIsPublic, clone, checkPermission)
 * - stores/location.ts (isInShare, activeShareID, activeShare, inShareRoot)
 * - components/molecule/CopyBox.vue (share link display and copy)
 * - components/organism/ShareModal.vue (opening share modal, making share public)
 */

test.describe('Share Browsing', () => {
    test('should create public share and browse via share link', async ({ page, api }) => {
        await createFolderWithFile(api, 'ShareBrowseFolder', 'shared-file.txt')
        await login(page)

        // Right-click to open context menu and click Share
        const folderCard = page.locator('[id^="file-card-"]').filter({ hasText: 'ShareBrowseFolder' })
        await folderCard.click({ button: 'right' })
        await page.locator('#filebrowser-container').getByRole('button', { name: 'Share' }).click()

        // Make the share public, which creates the share link
        const shareModal = page.locator('.fullscreen-modal')
        await shareModal.getByRole('button', { name: 'Private' }).click()
        const shareUrl = await shareModal.getByText(/\/files\/share\//).innerText()

        // Navigate to the share URL as unauthenticated user
        await page.context().clearCookies()
        await page.goto(shareUrl)

        // The shared folder heading should show the folder name
        await expect(page.locator('h3').filter({ hasText: 'ShareBrowseFolder' }).first()).toBeVisible()

        // The shared file should be visible
        await expect(page.getByText('shared-file.txt')).toBeVisible()

        // The "Log In" button should be visible (unauthenticated)
        await expect(page.getByRole('button', { name: 'Log In' })).toBeVisible()

        // A signed-in user who is not an accessor sees the same file
        await createUser(api, 'share_visitor', 'sharevisitor1')
        await login(page, 'share_visitor', 'sharevisitor1')
        await page.goto(shareUrl)
        await expect(page.getByText('shared-file.txt')).toBeVisible()
    })

    test('should navigate to shared root page', async ({ page, login: _login }) => {
        // Navigate to the shared files root
        await page.getByRole('button', { name: 'Shared' }).click()
        await page.waitForURL('**/files/share')

        // Should show either shared files or the "No files shared with you" message
        const noShared = page.getByText('No files shared with you')
        const sharedFiles = page.locator('[id^="file-card-"]')
        await expect(noShared.or(sharedFiles.first())).toBeVisible()
    })

    test('should show single Shared breadcrumb on share root page', async ({ page, login: _login }) => {
        // Navigate to the shared files root
        await page.getByRole('button', { name: 'Shared' }).click()
        await page.waitForURL('**/files/share')

        // Wait for the page content to load
        const noShared = page.getByText('No files shared with you')
        const sharedFiles = page.locator('[id^="file-card-"]')
        await expect(noShared.or(sharedFiles.first())).toBeVisible()

        // The breadcrumb bar should contain exactly one "Shared" entry, not two.
        // The chevron separator only appears between crumb entries (v-if="index > 0"),
        // so if there are two crumbs there will be exactly one chevron.
        const breadcrumbBar = page.locator('.flex.h-max.w-full.items-center.border-t')
        await expect(breadcrumbBar).toBeVisible()

        const chevrons = breadcrumbBar.locator('.tabler-icon-chevron-right')
        await expect(chevrons).toHaveCount(0)

        const sharedCrumbs = breadcrumbBar.getByText('Shared', { exact: true })
        await expect(sharedCrumbs).toHaveCount(1)
    })

    test('should not throw during back-navigation from a share into the share root', async ({ page, api }) => {
        // Reproduces a regression where navigating from a specific share URL
        // back to /files/share triggers a Vue lifecycle error:
        //   [Vue warn]: Unhandled error during execution of component update
        //     at <FileBrowser key=0 > at <Share onVnodeUnmounted=fn ... >
        // Underlying: TypeError: Cannot read properties of null (reading 'insertBefore')
        // emitted while pages/files/share.vue swaps its v-if branch from <NuxtPage> to <FileBrowser>.

        const pageErrors: Error[] = []
        const consoleWarnings: string[] = []

        page.on('pageerror', (err) => {
            pageErrors.push(err)
        })
        page.on('console', (msg) => {
            const type = msg.type()
            if (type === 'warning' || type === 'error') {
                consoleWarnings.push(`[${type}] ${msg.text()}`)
            }
        })

        const fileID = await createFolderWithFile(api, 'ShareBrowseFolder', 'shared-file.txt')
        const { data: share } = await api.shares.createFileShare({ fileID })
        await login(page)

        // Build SPA history: home -> /files/share -> share file -> back lands at /files/share.
        // Use the in-page Vue Router so the navigation is a real SPA transition (the bug
        // does not reproduce on a hard page load).
        await page.evaluate(async (target) => {
            const router = (
                window as unknown as { useNuxtApp: () => { $router: { push: (p: string) => Promise<unknown> } } }
            ).useNuxtApp().$router
            await router.push('/files/home')
            await new Promise((r) => setTimeout(r, 200))
            await router.push('/files/share')
            await new Promise((r) => setTimeout(r, 400))
            await router.push(target)
            await new Promise((r) => setTimeout(r, 600))
        }, `/files/share/${share.shareID}`)

        // Wait until the share file content is mounted before going back.
        await expect(page.locator('h3').filter({ hasText: 'ShareBrowseFolder' }).first()).toBeVisible()

        await page.evaluate(async () => {
            ;(window as unknown as { useNuxtApp: () => { $router: { back: () => void } } }).useNuxtApp().$router.back()
            await new Promise((r) => setTimeout(r, 800))
        })

        await page.waitForURL('**/files/share/**')

        const vueWarnings = consoleWarnings.filter((m) => m.includes('[Vue warn]'))
        const insertBeforeErrors = [...pageErrors.map((e) => e.message), ...consoleWarnings].filter((m) =>
            m.includes("Cannot read properties of null (reading 'insertBefore')"),
        )

        expect(vueWarnings, `Vue warnings on back-nav to share root:\n${vueWarnings.join('\n')}`).toEqual([])
        expect(
            insertBeforeErrors,
            `null insertBefore errors on back-nav to share root:\n${insertBeforeErrors.join('\n')}`,
        ).toEqual([])
    })

    test('should populate activeShare in Pinia when accessor navigates to private shared folder', async ({
        page,
        api,
    }) => {
        await createUser(api, 'share_accessor', 'shareaccess1')
        const fileID = await createFolderWithFile(api, 'PrivateShareFolder', 'accessor-file.txt')
        const { data: share } = await api.shares.createFileShare({ fileID, users: ['share_accessor'] })
        await api.shares.updateShareAccessorPermissions(share.shareID!, 'share_accessor', {
            canView: true,
            canEdit: true,
        })

        await login(page, 'share_accessor', 'shareaccess1')

        // Navigate to the Shared section
        await page.getByRole('button', { name: 'Shared' }).click()
        await page.waitForURL('**/files/share')

        // The shared folder should appear in the list
        const sharedFolderCard = page.locator('[id^="file-card-"]').filter({ hasText: 'PrivateShareFolder' })
        await expect(sharedFolderCard).toBeVisible()

        // Navigate into the shared folder
        await sharedFolderCard.dblclick()

        // The folder heading should be visible
        await expect(page.locator('h3').filter({ hasText: 'PrivateShareFolder' }).first()).toBeVisible()

        // The file inside the shared folder should be visible
        await expect(page.getByText('accessor-file.txt')).toBeVisible()

        // An accessor with edit permission can change the shared folder
        await createFolder(page, 'AccessorFolder')
    })
})
