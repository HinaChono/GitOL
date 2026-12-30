import { expect, login, test, uiPath } from './fixtures'

test.describe('authentication and preferences', () => {
  test('rejects a wrong password, signs in, and signs out', async ({ page, info }) => {
    await page.goto(uiPath(info))
    await expect(page).toHaveURL(/\/ui\/login$/)
    await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()

    await page.locator('#login-password').fill('definitely-not-the-password')
    await page.locator('form button[type="submit"]').click()
    await expect(page.getByRole('alert')).toContainText('Incorrect password.')
    await expect(page.locator('#login-password')).toHaveValue('')

    await page.locator('#login-password').fill(info.admin_password)
    await page.locator('form button[type="submit"]').click()
    await expect(page).toHaveURL(/\/ui\/?$/)
    await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()
    await expect(page.getByText('Home NAS (demo)')).toBeVisible()
    await expect(page.getByRole('link', { name: new RegExp(`${info.owner}/${info.repos.main}`) })).toBeVisible()

    // Account menu -> sign out.
    await page.getByRole('button', { name: 'Account' }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/ui\/login$/)

    // Protected routes redirect back to login when logged out.
    await page.goto(uiPath(info, '/storages'))
    await expect(page).toHaveURL(/\/ui\/login$/)
  })

  test('switches language and theme and persists both', async ({ authedPage: page, info }) => {
    await expect(page.locator('html')).toHaveAttribute('lang', 'en')

    await page.getByRole('button', { name: 'Language' }).click()
    await page.getByRole('menuitem', { name: '简体中文' }).click()
    await expect(page.getByRole('heading', { level: 1, name: '仓库' })).toBeVisible()
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
    await expect(page.getByRole('link', { name: '访问令牌' })).toBeVisible()

    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: '仓库' })).toBeVisible()
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')

    await page.getByRole('button', { name: '语言' }).click()
    await page.getByRole('menuitem', { name: 'English' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()

    await page.getByRole('button', { name: /^Theme/ }).click()
    await page.getByRole('menuitem', { name: 'Dark' }).click()
    await expect(page.locator('html')).toHaveClass(/dark/)
    await page.reload()
    await expect(page.locator('html')).toHaveClass(/dark/)

    await page.getByRole('button', { name: /^Theme/ }).click()
    await page.getByRole('menuitem', { name: 'Light' }).click()
    await expect(page.locator('html')).not.toHaveClass(/dark/)
    await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  })

  test('validates the change password dialog without mutating credentials', async ({ authedPage: page }) => {
    await page.getByRole('button', { name: 'Account' }).click()
    await page.getByRole('menuitem', { name: 'Change password' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    await expect(dialog.getByRole('heading', { name: 'Change password' })).toBeVisible()

    await dialog.locator('#current-password').fill('current-password-123')
    await dialog.locator('#new-password').fill('short')
    await dialog.locator('#confirm-password').fill('short')
    await dialog.getByRole('button', { name: 'Update password' }).click()
    await expect(dialog.getByRole('alert')).toContainText('at least 12 characters')

    await dialog.locator('#new-password').fill('a-long-enough-password')
    await dialog.locator('#confirm-password').fill('a-different-password')
    await dialog.getByRole('button', { name: 'Update password' }).click()
    await expect(dialog.getByRole('alert')).toContainText('do not match')

    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toBeHidden()
    // Still logged in with the original session.
    await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()
  })

  test('navigates via the mobile sheet menu', async ({ page, info }) => {
    await login(page, info)
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(uiPath(info))
    await expect(page.getByRole('button', { name: 'Open navigation menu' })).toBeVisible()
    await expect(page.locator('header nav')).toBeHidden()

    await page.getByRole('button', { name: 'Open navigation menu' }).click()
    const sheet = page.getByRole('dialog')
    await expect(sheet).toBeVisible()
    await sheet.getByRole('link', { name: 'Access tokens' }).click()
    await expect(page).toHaveURL(/\/ui\/tokens$/)
    await expect(page.getByRole('heading', { level: 1, name: 'Access tokens' })).toBeVisible()
    await expect(sheet).toBeHidden()
  })
})
