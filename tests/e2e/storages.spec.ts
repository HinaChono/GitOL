import { expect, test } from './fixtures'

test.describe('storage connections', () => {
  test('shows seeded storage health and re-runs a capability probe', async ({ authedPage: page, info }) => {
    await page.getByRole('navigation', { name: 'Menu' }).getByRole('link', { name: 'Storage', exact: true }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Storage connections' })).toBeVisible()

    const seeded = page.locator('div.rounded-2xl').filter({ hasText: info.storage_id })
    await expect(seeded).toBeVisible()
    await expect(seeded.getByRole('heading', { name: 'Home NAS (demo)' })).toBeVisible()
    await expect(seeded.getByText('Conditional writes (CAS)').first()).toBeVisible()
    await expect(seeded.getByText('3 repositories')).toBeVisible()
    await expect(seeded.getByText('Read after write')).toBeVisible()

    await seeded.getByRole('button', { name: 'Test connection' }).click()
    await expect(seeded.getByText('Connection verified — capabilities look good.')).toBeVisible()
    await expect(seeded.getByText('Full multi-writer').first()).toBeVisible()
    await expect(seeded.getByText('Exclusive MKCOL').first()).toBeVisible()

    await seeded.getByRole('button', { name: 'Refresh storage' }).click()
    await expect(page.getByText('Storage refreshed').first()).toBeVisible()
  })

  test('validates inputs, adds a WebDAV storage, attaches it, edits it and deletes both', async ({ authedPage: page, info }) => {
    await page.getByRole('navigation', { name: 'Menu' }).getByRole('link', { name: 'Storage', exact: true }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Storage connections' })).toBeVisible()

    // Open the add dialog and exercise validation.
    await page.getByRole('button', { name: 'Add storage' }).first().click()
    let dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('heading', { name: 'Add storage' })).toBeVisible()
    await expect(dialog.locator('#s3-endpoint')).toBeVisible()

    await dialog.getByRole('button', { name: 'Save storage' }).click()
    await expect(dialog.getByRole('alert')).toContainText('Connection ID is required')

    await dialog.locator('#storage-id').fill('e2e-dav')
    await dialog.getByRole('button', { name: 'Test connection' }).click()
    await expect(dialog.getByRole('alert')).toContainText('Endpoint, region, bucket, access key and secret key are required')

    // Switch to WebDAV + initialize mode and fill real harness values.
    await dialog.locator('#storage-type').click()
    await page.getByRole('option', { name: 'WebDAV' }).click()
    await dialog.locator('#storage-description').fill('E2E Folder')
    await expect(dialog.getByRole('button', { name: /Initialize a new storage folder/ })).toHaveAttribute('aria-pressed', 'true')
    await dialog.locator('#dav-url').fill(info.new_storage_url)
    await dialog.locator('#dav-user').fill(info.new_storage_user)
    await dialog.locator('#dav-pass').fill(info.new_storage_password)

    await dialog.getByRole('button', { name: /Advanced options/ }).click()
    await expect(dialog.locator('#storage-coordination')).toBeVisible()
    await expect(dialog.getByText('Write coordination')).toBeVisible()

    await dialog.getByRole('button', { name: 'Test connection' }).click()
    await expect(dialog.getByText('Connection verified — capabilities look good.')).toBeVisible()
    await expect(dialog.getByText('Full multi-writer').first()).toBeVisible()
    await expect(dialog.getByText('Server LOCK').first()).toBeVisible()

    await dialog.getByRole('button', { name: 'Save storage' }).click()
    await expect(page.getByText('Storage connection saved').first()).toBeVisible()
    await expect(dialog).toBeHidden()

    let card = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-dav' })
    await expect(card).toBeVisible()
    await expect(card.getByRole('heading', { name: 'E2E Folder' })).toBeVisible()
    await expect(card.getByText('0 repositories')).toBeVisible()

    // Editing: rename the display name.
    await card.getByRole('button', { name: 'Edit storage' }).click()
    dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('heading', { name: 'Edit storage' })).toBeVisible()
    await expect(dialog.locator('#storage-id')).toBeDisabled()
    await expect(dialog.locator('#dav-url')).toHaveValue(info.new_storage_url.replace(/\/$/, ''))
    await expect(dialog.locator('#dav-pass')).toHaveValue('')
    await expect(dialog.getByText('Leave blank to keep the existing secret.')).toBeVisible()
    await dialog.locator('#storage-description').fill('E2E Folder Renamed')
    await dialog.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('Storage connection updated').first()).toBeVisible()
    await expect(dialog).toBeHidden()
    card = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-dav' })
    await expect(card.getByRole('heading', { name: 'E2E Folder Renamed' })).toBeVisible()

    // Adding a second connection to the same root (even in initialize mode) is
    // rejected before touching the folder.
    await page.getByRole('button', { name: 'Add storage' }).first().click()
    dialog = page.getByRole('dialog')
    await dialog.locator('#storage-id').fill('e2e-dup')
    await dialog.locator('#storage-type').click()
    await page.getByRole('option', { name: 'WebDAV' }).click()
    await dialog.locator('#storage-description').fill('E2E Duplicate')
    await dialog.locator('#dav-url').fill(info.new_storage_url)
    await dialog.locator('#dav-user').fill(info.new_storage_user)
    await dialog.locator('#dav-pass').fill(info.new_storage_password)
    await dialog.getByRole('button', { name: 'Save storage' }).click()
    await expect(dialog.getByRole('alert')).toContainText('Another storage connection already points to this storage root.')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toBeHidden()

    // "Attach existing" adopts the manifest owner of an initialized folder.
    await page.getByRole('button', { name: 'Add storage' }).first().click()
    dialog = page.getByRole('dialog')
    await dialog.locator('#storage-id').fill('e2e-attach')
    await dialog.locator('#storage-type').click()
    await page.getByRole('option', { name: 'WebDAV' }).click()
    await dialog.getByRole('button', { name: /Attach existing GitOL storage/ }).click()
    await expect(dialog.locator('#storage-owner')).toHaveCount(0)
    await dialog.locator('#storage-description').fill('E2E Attached')
    await dialog.locator('#dav-url').fill(info.attach_storage_url)
    await dialog.getByRole('button', { name: 'Save storage' }).click()
    await expect(page.getByText('Storage connection saved').first()).toBeVisible()
    await expect(dialog).toBeHidden()
    const attached = page.locator('div.rounded-2xl').filter({ hasText: 'e2e-attach' })
    await expect(attached).toBeVisible()
    await expect(attached.getByRole('heading', { name: 'E2E Attached' })).toBeVisible()

    // Delete both test connections (local config only).
    for (const id of ['e2e-attach', 'e2e-dav']) {
      const target = page.locator('div.rounded-2xl').filter({ hasText: id })
      await target.getByRole('button', { name: 'Delete connection' }).click()
      const confirm = page.getByRole('dialog')
      await expect(confirm.getByRole('heading', { name: `Remove storage connection “${id}”?` })).toBeVisible()
      await confirm.getByRole('button', { name: 'Delete connection' }).click()
      await expect(page.getByText('Storage connection deleted').first()).toBeVisible()
      await expect(confirm).toBeHidden()
      await expect(page.locator('div.rounded-2xl').filter({ hasText: id })).toHaveCount(0)
    }
    await expect(page.locator('div.rounded-2xl').filter({ hasText: info.storage_id })).toBeVisible()
  })
})
