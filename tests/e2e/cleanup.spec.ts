import { expect, settle, test, uiPath } from './fixtures'
import { seedPush } from './git'

test.describe('multi-cloud connections and repository owner', () => {
  test('creates a repo on two clouds, edits owner, removes one cloud copy and deletes it', async ({ authedPage: page, info }) => {
    const repo = 'cloud-workflow'
    const newOwner = 'renamed-owner'
    const fullName = `${info.owner}/${repo}`

    // Add an attach-mode storage connection through the UI (no owner field).
    await page.goto(uiPath(info, '/storages'))
    await expect(page.getByRole('heading', { level: 1, name: 'Storage connections' })).toBeVisible()
    await page.getByRole('button', { name: 'Add storage' }).first().click()
    let dialog = page.getByRole('dialog')
    await dialog.locator('#storage-id').fill('e2e-conn')
    await dialog.locator('#storage-type').click()
    await page.getByRole('option', { name: 'WebDAV' }).click()
    await dialog.locator('#storage-description').fill('E2E Connection')
    await dialog.getByRole('button', { name: /Attach existing GitOL storage/ }).click()
    await expect(dialog.locator('#storage-owner')).toHaveCount(0)
    await dialog.locator('#dav-url').fill(info.attach_storage_url)
    await dialog.getByRole('button', { name: 'Save storage' }).click()
    await expect(page.getByText('Storage connection saved').first()).toBeVisible()
    await expect(dialog).toBeHidden()
    const connStorageCard = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })
    await expect(connStorageCard).toBeVisible()
    await expect(connStorageCard.getByRole('heading', { name: 'E2E Connection' })).toBeVisible()

    // Create a repository connected to both clouds at once.
    await page.goto(uiPath(info, '/repos/new'))
    await expect(page.getByRole('heading', { level: 1, name: 'Create a repository' })).toBeVisible()
    await page.locator('#repo-owner').fill(info.owner)
    await page.locator('#repo-name').fill(repo)
    const seededCloud = page.getByRole('button', { name: /Home NAS \(demo\)/ })
    await expect(seededCloud).toBeVisible()
    if ((await seededCloud.getAttribute('aria-pressed')) !== 'true') await seededCloud.click()
    const extraCloud = page.getByRole('button', { name: /E2E Connection/ })
    await extraCloud.click()
    await expect(extraCloud).toHaveAttribute('aria-pressed', 'true')
    await page.getByRole('button', { name: 'Create repository' }).click()
    await expect(page).toHaveURL(new RegExp(`/repos/${info.owner}/${repo}$`))
    await expect(page.getByRole('heading', { name: 'This repository is empty' })).toBeVisible()

    // Push real content; the local repo serves it immediately while both clouds converge.
    seedPush(info, repo, { 'README.md': '# Cloud Workflow\n\nReplicated across clouds.\n', 'notes.txt': 'hello clouds\n' }, 'feat: multi-cloud seed')
    await page.reload()
    await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Cloud Workflow' })).toBeVisible()

    // Settings shows both connections and lets us edit the per-repo owner.
    await page.goto(uiPath(info, `/repos/${info.owner}/${repo}/settings`))
    await expect(page.getByRole('heading', { level: 2, name: 'Repository settings' })).toBeVisible()
    const extraCard = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })
    await expect(extraCard).toBeVisible()
    await expect(extraCard.getByText('Synced', { exact: true })).toBeVisible({ timeout: 15_000 })
    await expect(page.locator('div.rounded-2xl').filter({ hasText: info.storage_id }).getByText('Synced', { exact: true })).toBeVisible({ timeout: 15_000 })
    await page.locator('#settings-owner').fill(newOwner)
    await page.getByRole('button', { name: 'Save changes' }).click()
    await expect(page.getByText('Repository settings saved').first()).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`/repos/${newOwner}/${repo}/settings$`))
    await expect(page.locator('#settings-owner')).toHaveValue(newOwner)
    await expect(page.getByText(new RegExp(`/${newOwner}/${repo}\\.git`)).first()).toBeVisible()

    // Removing one cloud deletes its cloud copy but keeps the other connection.
    const renamedExtra = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })
    await renamedExtra.getByRole('button', { name: 'Remove cloud' }).click()
    const removeDialog = page.getByRole('dialog')
    await expect(removeDialog.getByRole('heading', { name: 'Remove cloud connection “e2e-conn”?' })).toBeVisible()
    await removeDialog.getByRole('button', { name: 'Remove cloud' }).click()
    await expect(page.getByText('Removed cloud connection e2e-conn').first()).toBeVisible()
    await expect(removeDialog).toBeHidden()
    await expect(page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })).toHaveCount(0)
    await expect(page.getByText('At least one cloud connection is required. Delete the whole repository below if it is no longer needed.')).toBeVisible()

    // Delete the repository under its new owner.
    await page.getByRole('button', { name: 'Delete repository' }).click()
    const deleteDialog = page.getByRole('dialog')
    const confirmBtn = deleteDialog.getByRole('button', { name: 'Delete permanently' })
    await expect(confirmBtn).toBeDisabled()
    await deleteDialog.locator('#delete-confirm').fill(`${newOwner}/${repo}`)
    await confirmBtn.click()
    await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui')
    await expect(page.getByText('Repository deleted').first()).toBeVisible()
    await settle(page)
    await expect(page.getByRole('link', { name: new RegExp(`${newOwner}\\\\s*/\\\\s*${repo}`) })).toHaveCount(0)

    // Removing the now-empty local storage connection succeeds.
    await page.goto(uiPath(info, '/storages'))
    const deleteCard = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })
    await deleteCard.getByRole('button', { name: 'Delete connection' }).click()
    const confirm = page.getByRole('dialog')
    await expect(confirm.getByRole('heading', { name: 'Remove storage connection “e2e-conn”?' })).toBeVisible()
    await confirm.getByRole('button', { name: 'Delete connection' }).click()
    await expect(page.getByText('Storage connection deleted').first()).toBeVisible()
    await expect(page.locator('div.rounded-2xl').filter({ hasText: 'e2e-conn' })).toHaveCount(0)
    await expect(page.locator('div.rounded-2xl').filter({ hasText: info.storage_id })).toBeVisible()
  })
})
