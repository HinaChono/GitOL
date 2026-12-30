import { expect, test } from './fixtures'

test.describe('access tokens', () => {
  test('shows the one-time secret, lists the token and revokes it', async ({ authedPage: page, info }) => {
    await page.getByRole('link', { name: 'Access tokens' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Access tokens' })).toBeVisible()
    await expect(page.getByText('e2e-fixture')).toBeVisible()

    await page.getByRole('button', { name: 'Create token' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('heading', { name: 'Create token' })).toBeVisible()

    // Validation: empty label.
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await expect(dialog.getByRole('alert')).toContainText('Label is required')

    await dialog.locator('#token-label').fill('playwright-token')
    await dialog.getByRole('button', { name: 'Create token' }).click()

    // One-time secret dialog.
    const secretDialog = page.getByRole('dialog')
    await expect(secretDialog.getByRole('heading', { name: 'Token created' })).toBeVisible()
    const secret = (await secretDialog.locator('code').first().textContent())?.trim() ?? ''
    expect(secret).toMatch(/^gitol_pat_[0-9a-f]{16}_/)
    await secretDialog.getByRole('button', { name: 'Done' }).click()
    await expect(secretDialog).toBeHidden()

    // The secret is never shown again in list responses.
    const listResp = await page.request.get(`${info.base_url}/api/v1/tokens`)
    const listBody = await listResp.text()
    expect(listBody).toContain('playwright-token')
    expect(listBody).not.toContain(secret)

    const row = page.locator('li').filter({ hasText: 'playwright-token' })
    await expect(row).toBeVisible()
    await expect(row.getByText('repo:read')).toBeVisible()
    await expect(row.getByText('repo:write')).toBeVisible()

    await row.getByRole('button', { name: 'Revoke' }).click()
    const confirm = page.getByRole('dialog')
    await expect(confirm.getByRole('heading', { name: /Revoke token/ })).toBeVisible()
    await confirm.getByRole('button', { name: 'Revoke' }).click()
    await expect(page.getByText('Token revoked').first()).toBeVisible()
    await expect(page.locator('li').filter({ hasText: 'playwright-token' })).toHaveCount(0)
  })
})
