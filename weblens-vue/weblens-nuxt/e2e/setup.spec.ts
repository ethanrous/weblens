import { test, expect } from './fixtures'

test.use({ initRole: '' })

test.describe('Setup Page', () => {
    test('should redirect to setup page when server is uninitialized', async ({ page }) => {
        await page.goto('/')
        await page.waitForURL('**/setup')
        await expect(page).toHaveURL(/\/setup$/)
    })

    test('should complete server setup and sign in the owner', async ({ page }) => {
        await page.goto('/setup')

        // Fill in the server name
        await page.getByPlaceholder('Server Name').fill('Test Server')

        // Fill in the owner display name
        await page.getByPlaceholder('Owner Display Name').fill('Test Admin')

        // Verify the owner username was auto-populated from the display name
        await expect(page.getByPlaceholder('Owner Username')).toHaveValue('test_admin')

        await page.getByPlaceholder('Owner Username').fill('Bad User-Name!')
        await expect(page.getByPlaceholder('Owner Username')).toHaveValue('bad_username')

        // Fill in the owner password
        await page.getByPlaceholder('Owner Password').fill('password123')

        // There is only one kind of server
        await expect(page.getByText(/core|backup/i)).toHaveCount(0)

        await page.getByRole('button', { name: 'Set up server' }).click()

        await page.waitForURL('**/files/home')
    })
})
