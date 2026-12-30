import fs from 'node:fs'
import path from 'node:path'
import { expect, repoPath, settle, test, uiPath } from './fixtures'
import { pushChange, seedPush } from './git'

test.describe('repository browser', () => {
  test('browses the seeded demo repository end to end', async ({ authedPage: page, info }) => {
    const main = info.repos.main
    const table = page.getByRole('table')
    await page.goto(uiPath(info))
    await page.getByRole('link', { name: new RegExp(`${info.owner}\\s*/\\s*${main}`) }).click()
    await expect(page.getByRole('heading', { level: 1, name: new RegExp(`${info.owner}\\s*/\\s*${main}`) })).toBeVisible()
    await expect(page.getByText('Private')).toBeVisible()

    // Directory listing + README rendering.
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
    await expect(table.getByRole('button', { name: 'cmd', exact: true })).toBeVisible()
    const readme = page.locator('.markdown-body')
    await expect(readme.getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
    await expect(readme.getByRole('heading', { name: 'Why Aurora' })).toBeVisible()
    await expect(readme.locator('table')).toBeVisible()
    await expect(readme.locator('pre code').first()).toContainText('go run ./cmd/aurora')
    await expect(page.getByRole('tab', { name: 'Preview' }).first()).toHaveAttribute('aria-selected', 'true')
    await page.getByRole('tab', { name: 'Code' }).first().click()
    await expect(readme).toHaveCount(0)
    await expect(page.locator('.code-surface').first()).toContainText('Aurora Notes')
    await page.getByRole('tab', { name: 'Preview' }).first().click()
    await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
    // Relative image and links are rewritten to the raw/repo routes.
    await expect(readme.locator('img[alt="Aurora Notes"]')).toHaveAttribute('src', /\/blob\/|\/raw\?|\/api\/v1\/repos\/.*\/raw\?ref=main&path=assets%2Flogo\.svg/)
    const startedLink = readme.getByRole('link', { name: 'Getting started' })
    await expect(startedLink).toHaveAttribute('href', /path=docs%2Fgetting-started\.md/)
    await expect(readme.getByRole('link', { name: 'License' })).toHaveAttribute('href', /path=LICENSE/)

    // Directory drill-down.
    await table.getByRole('button', { name: 'cmd', exact: true }).click()
    await expect(table.getByRole('button', { name: 'aurora', exact: true })).toBeVisible()
    await table.getByRole('button', { name: 'aurora', exact: true }).click()
    await expect(table.getByRole('button', { name: 'main.go', exact: true })).toBeVisible()
    await table.getByRole('button', { name: 'main.go', exact: true }).click()
    await expect(page.locator('.code-surface')).toBeVisible()
    await expect(page.locator('.code-surface code.hljs')).toContainText('func main()')
    await expect(page.locator('.code-surface .hljs-keyword').first()).toBeVisible()
    await expect(page.getByRole('button', { name: 'Copy path' })).toBeVisible()

    // Download raw file from the file view.
    const [rawDownload] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('button', { name: 'Download raw file' }).click(),
    ])
    expect(rawDownload.suggestedFilename()).toBe('main.go')

    // History filtered by file path.
    await page.getByRole('link', { name: 'View history' }).click()
    await expect(page).toHaveURL(/\/commits\?/)
    await expect(page.getByText('Filtered by path cmd/aurora/main.go')).toBeVisible()
    await expect(page.getByRole('link', { name: /feat\(synced\)|feat\(sync\)|feat\(ui\)|chore: bootstrap/ }).first()).toBeVisible()

    // Switch back to the full commit list.
    await page.getByRole('link', { name: 'Show all history' }).click()
    await expect(page.getByRole('link', { name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'chore: bootstrap aurora-notes workspace' })).toBeVisible()

    // Commit detail + diff.
    await page.getByRole('link', { name: 'docs: polish README for the v0.0.1 release' }).click()
    await expect(page).toHaveURL(/\/commits\/[0-9a-f]{40}/)
    await expect(page.getByRole('heading', { level: 2, name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
    await expect(page.getByText(/Authored .* by Mina Zhou/)).toBeVisible()
    await expect(page.getByText('4 files changed')).toBeVisible()
    await expect(page.getByText('README.md', { exact: true }).first()).toBeVisible()
    await expect(page.locator('[data-diff-line="add"]').first()).toBeVisible()

    await page.getByRole('link', { name: 'Back to commits' }).click()
    await expect(page.getByRole('heading', { level: 2, name: 'Commits' })).toBeVisible()

    // Ref selector: switch to the feature branch and back.
    await page.getByRole('link', { name: 'Code', exact: true }).click()
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
    await page.getByRole('combobox', { name: 'Switch branch or tag' }).click()
    await page.getByRole('option', { name: /feature\/sync-engine/ }).click()
    await expect(page).toHaveURL(/ref=feature%2Fsync-engine/)
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
    await page.getByRole('combobox', { name: 'Switch branch or tag' }).click()
    await page.getByRole('option', { name: /main/ }).click()
    await expect(page).not.toHaveURL(/ref=/)
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()

    // Clone dialog.
    await page.getByRole('button', { name: 'Clone', exact: true }).click()
    const cloneDialog = page.getByRole('dialog')
    await expect(cloneDialog.getByRole('heading', { name: 'Clone this repository' })).toBeVisible()
    const cloneUrl = `${info.base_url}/${info.owner}/${main}.git`
    await expect(cloneDialog.getByText(cloneUrl, { exact: true })).toBeVisible()
    await expect(cloneDialog.getByText(`git clone ${cloneUrl}`, { exact: true })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(cloneDialog).toBeHidden()

    // ZIP archive download.
    const [archive] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('link', { name: 'Download ZIP' }).click(),
    ])
    expect(archive.suggestedFilename()).toBe(`${main}.zip`)

    // Branches and tags.
    await page.getByRole('link', { name: 'Branches' }).click()
    await expect(page.getByRole('heading', { level: 2, name: 'Branches' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'main', exact: true })).toBeVisible()
    await expect(page.getByText('default', { exact: true }).first()).toBeVisible()
    await expect(page.getByRole('link', { name: 'feature/sync-engine' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Delete branch' })).toHaveCount(1)

    await page.getByRole('link', { name: 'Tags' }).click()
    await expect(page.getByRole('heading', { level: 2, name: 'Tags' })).toBeVisible()
    const tagRow = page.locator('tr').filter({ hasText: 'v0.0.1' })
    await expect(tagRow).toBeVisible()
    await expect(tagRow.getByText('annotated')).toBeVisible()
    await expect(tagRow.getByText('v0.0.1 — first public release')).toBeVisible()

    // Small second repository renders its README and commit.
    await page.goto(uiPath(info, repoPath(info, info.repos.small)))
    await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'dotfiles' })).toBeVisible()
    await page.getByRole('link', { name: 'Commits' }).click()
    await expect(page.getByRole('link', { name: 'chore: import portable dotfiles' })).toBeVisible()

    // Empty repository shows the push guide.
    await page.goto(uiPath(info, repoPath(info, info.repos.empty)))
    await expect(page.getByRole('heading', { name: 'This repository is empty' })).toBeVisible()
    await expect(page.getByText('git push -u origin main').first()).toBeVisible()
  })

  test('creates a repository, pushes real commits, restores a snapshot and deletes it', async ({ authedPage: page, info }) => {
    const repo = 'e2e-workflow'
    const fullName = `${info.owner}/${repo}`
    const table = page.getByRole('table')
    const readme = page.locator('.markdown-body')
    await page.goto(uiPath(info, '/repos/new'))
    await expect(page.getByRole('heading', { level: 1, name: 'Create a repository' })).toBeVisible()

    // Cloud cards: single seeded cloud is pre-selected and can be toggled.
    const cloudCard = page.getByRole('button', { name: /Home NAS \(demo\)/ })
    await expect(cloudCard).toBeVisible()
    if ((await cloudCard.getAttribute('aria-pressed')) !== 'true') await cloudCard.click()
    await expect(cloudCard).toHaveAttribute('aria-pressed', 'true')
    await page.locator('#repo-owner').fill(info.owner)
    await page.locator('#repo-name').fill(repo)
    await page.locator('#repo-description').fill('Created by Playwright')
    await expect(page.getByRole('radio', { name: /SHA-1/ })).toHaveAttribute('aria-checked', 'true')
    await page.getByRole('button', { name: 'Create repository' }).click()
    await expect(page).toHaveURL(new RegExp(`/repos/${info.owner}/${repo}$`))
    await expect(page.getByRole('heading', { name: 'This repository is empty' })).toBeVisible()
    await expect(page.getByText(`git remote add origin ${info.base_url}/${fullName}.git`).first()).toBeVisible()

    // Real git push #1.
    const firstSha = seedPush(
      info,
      repo,
      {
        'README.md': '# E2E Workflow\n\nFirst version.\n\n- one\n- two\n',
        'src/app.ts': 'export const answer = 42\n',
      },
      'feat: first commit',
      '2026-12-27T10:00:00Z',
    )
    expect(firstSha).toMatch(/^[0-9a-f]{40}$/)

    await page.reload()
    await expect(readme.getByRole('heading', { level: 1, name: 'E2E Workflow' })).toBeVisible()
    await expect(readme.getByText('First version.')).toBeVisible()
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
    await expect(table.getByRole('button', { name: 'src', exact: true })).toBeVisible()

    // Real git push #2.
    const secondSha = pushChange(
      info,
      repo,
      {
        'README.md': '# E2E Workflow\n\nSecond version.\n\n- one\n- two\n- three\n',
        'docs/notes.md': 'notes v2\n',
      },
      'feat: second commit',
      '2026-12-27T11:00:00Z',
    )
    expect(secondSha).not.toBe(firstSha)

    await page.reload()
    await expect(readme.getByText('Second version.')).toBeVisible()
    await expect(table.getByRole('button', { name: 'docs', exact: true })).toBeVisible()

    // Commit list shows both commits and the diff of the latest.
    await page.getByRole('link', { name: 'Commits' }).click()
    await expect(page.getByRole('link', { name: 'feat: second commit' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'feat: first commit' })).toBeVisible()
    await page.getByRole('link', { name: 'feat: second commit' }).click()
    await expect(page.getByRole('heading', { level: 2, name: 'feat: second commit' })).toBeVisible()
    await expect(page.getByText('2 files changed')).toBeVisible()
    await expect(page.getByText('Second version.')).toBeVisible()
    await expect(page.getByText('docs/notes.md', { exact: true }).first()).toBeVisible()
    await expect(page.getByText(new RegExp(`^${secondSha.slice(0, 7)}[0-9a-f]*$`)).first()).toBeVisible()

    // Settings: metadata + snapshots.
    await page.getByRole('link', { name: 'Settings' }).click()
    await expect(page.getByRole('heading', { level: 2, name: 'Repository settings' })).toBeVisible()
    await page.locator('#settings-description').fill('Updated by Playwright')
    await page.getByRole('button', { name: 'Save changes' }).click()
    await expect(page.getByText('Repository settings saved').first()).toBeVisible()
    await expect(page.getByText('Generation 3', { exact: true })).toBeVisible()
    await expect(page.getByText('Generation 2', { exact: true })).toBeVisible()
    await expect(page.locator('li').filter({ hasText: 'Generation 4' })).toContainText('current')

    // Restore generation 2 -> a new revision with the old tree.
    await page.locator('li').filter({ hasText: 'Generation 2' }).getByRole('button', { name: 'Restore', exact: true }).click()
    const restoreDialog = page.getByRole('dialog')
    await expect(restoreDialog.getByRole('heading', { name: 'Restore generation 2?' })).toBeVisible()
    await restoreDialog.getByRole('button', { name: 'Restore snapshot' }).click()
    await expect(page.getByText('Restored from generation 2').first()).toBeVisible()
    const currentRow = page.locator('li').filter({ hasText: 'current' })
    await expect(currentRow).toContainText('Generation 5')
    await expect(currentRow.getByRole('button')).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Restore', exact: true })).toHaveCount(3)

    await page.getByRole('link', { name: 'Code', exact: true }).click()
    await expect(page.locator('.markdown-body').getByText('First version.')).toBeVisible()
    await expect(table.getByRole('button', { name: 'docs', exact: true })).toHaveCount(0)
    await expect(table.getByRole('button', { name: 'src', exact: true })).toBeVisible()

    // Delete with typed confirmation.
    await page.getByRole('link', { name: 'Settings' }).click()
    await page.getByRole('button', { name: 'Delete repository' }).click()
    const deleteDialog = page.getByRole('dialog')
    await expect(deleteDialog.getByRole('heading', { name: `Delete ${fullName}?` })).toBeVisible()
    const confirmBtn = deleteDialog.getByRole('button', { name: 'Delete permanently' })
    await expect(confirmBtn).toBeDisabled()
    await deleteDialog.locator('#delete-confirm').fill('acme/not-it')
    await expect(confirmBtn).toBeDisabled()
    await expect(deleteDialog.getByText('Type the exact owner/name to confirm')).toBeVisible()
    await deleteDialog.locator('#delete-confirm').fill(fullName)
    await expect(confirmBtn).toBeEnabled()
    await confirmBtn.click()
    await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui')
    await expect(page.getByText('Repository deleted').first()).toBeVisible()
    await settle(page)
    await expect(page.getByRole('link', { name: new RegExp(fullName) })).toHaveCount(0)
    await expect(page.getByRole('link', { name: /aurora-notes/ }).first()).toBeVisible()
  })
})
