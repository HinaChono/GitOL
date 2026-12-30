import fs from 'node:fs'
import path from 'node:path'
import type { Browser, Page } from '@playwright/test'
import { expect, login, repoPath, settle, test, uiPath, type E2EInfo } from './fixtures'

const SHOTS_DIR = path.resolve(__dirname, '../../docs/assets/screenshots')

async function shot(page: Page, name: string) {
  await page.screenshot({ path: path.join(SHOTS_DIR, name), animations: 'disabled', caret: 'hide' })
}

async function waitReadme(page: Page) {
  await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
  await expect
    .poll(async () =>
      page.locator('.markdown-body img').first().evaluate((el) => {
        const img = el as HTMLImageElement
        return img.complete && img.naturalWidth > 0
      }),
    )
    .toBe(true)
}

async function openRepo(page: Page, info: E2EInfo) {
  await page.goto(uiPath(info, repoPath(info, info.repos.main)))
  await waitReadme(page)
  await settle(page)
}

test('captures documentation screenshots from the seeded instance', async ({ browser, info }) => {
  test.setTimeout(240_000)
  fs.mkdirSync(SHOTS_DIR, { recursive: true })

  // --- Logged-out login page (desktop + mobile) ---
  const guestCtx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US', colorScheme: 'light' })
  const guest = await guestCtx.newPage()
  await guest.goto(uiPath(info, '/login'))
  await expect(guest.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
  await settle(guest)
  await shot(guest, 'login-desktop.png')
  await guest.setViewportSize({ width: 390, height: 844 })
  await settle(guest)
  await shot(guest, 'login-mobile.png')
  await guestCtx.close()

  // --- Desktop light session ---
  const lightCtx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US', colorScheme: 'light' })
  const page = await lightCtx.newPage()
  await login(page, info)

  await expect(page.getByRole('link', { name: new RegExp(`${info.owner}/${info.repos.main}`) }).first()).toBeVisible()
  await settle(page)
  await shot(page, 'dashboard-desktop.png')

  await page.goto(uiPath(info, '/storages'))
  await expect(page.getByRole('heading', { name: 'Home NAS (demo)' })).toBeVisible()
  await page.getByRole('button', { name: 'Test connection' }).first().click()
  await expect(page.getByText('Connection verified — capabilities look good.').first()).toBeVisible()
  await settle(page)
  await shot(page, 'storages-desktop.png')

  await openRepo(page, info)
  await shot(page, 'repo-code-desktop.png')

  const base = repoPath(info, info.repos.main)
  await page.goto(uiPath(info, `${base}?path=internal%2Fsync%2Fengine.go`))
  await expect(page.locator('.code-surface code.hljs')).toContainText('package sync')
  await settle(page)
  await shot(page, 'repo-file-desktop.png')

  await page.goto(uiPath(info, `${base}/commits`))
  await expect(page.getByRole('link', { name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
  await settle(page)
  await shot(page, 'commits-desktop.png')

  const commitsRes = await page.request.get(
    `${info.base_url}/api/v1/repos/${info.owner}/${info.repos.main}/commits?ref=main&limit=1`,
  )
  const sha = ((await commitsRes.json()) as { items: { sha: string }[] }).items[0].sha
  await page.goto(uiPath(info, `${base}/commits/${sha}`))
  await expect(page.getByRole('heading', { level: 2, name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
  await expect(page.getByText(/files changed/)).toBeVisible()
  await settle(page)
  await shot(page, 'commit-detail-desktop.png')

  await page.goto(uiPath(info, `${base}/branches`))
  await expect(page.getByRole('link', { name: 'feature/sync-engine' })).toBeVisible()
  await settle(page)
  await shot(page, 'branches-desktop.png')

  await page.goto(uiPath(info, `${base}/tags`))
  await expect(page.locator('tr').filter({ hasText: 'v0.0.1' })).toBeVisible()
  await settle(page)
  await shot(page, 'tags-desktop.png')

  await page.goto(uiPath(info, `${base}/settings`))
  await expect(page.getByRole('heading', { name: 'Cloud connections' })).toBeVisible()
  await expect(page.locator('#settings-owner')).toBeVisible()
  await settle(page)
  await shot(page, 'settings-desktop.png')

  await page.goto(uiPath(info, '/tokens'))
  await expect(page.getByText('e2e-fixture')).toBeVisible()
  await settle(page)
  await shot(page, 'tokens-desktop.png')

  await page.goto(uiPath(info, '/system'))
  await expect(page.getByRole('heading', { name: 'Post-quantum cryptography' })).toBeVisible()
  await expect(page.getByText('GitOL version')).toBeVisible()
  await settle(page)
  await shot(page, 'system-desktop.png')

  // --- Dark theme (dashboard + code) ---
  await page.goto(uiPath(info, '/'))
  await expect(page.getByRole('link', { name: new RegExp(`${info.owner}/${info.repos.main}`) }).first()).toBeVisible()
  await page.getByRole('button', { name: /^Theme/ }).click()
  await page.getByRole('menuitem', { name: 'Dark' }).click()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await settle(page)
  await shot(page, 'dashboard-dark.png')
  await openRepo(page, info)
  await shot(page, 'repo-code-dark.png')

  // Back to light for later contexts.
  await page.getByRole('button', { name: /^Theme/ }).click()
  await page.getByRole('menuitem', { name: 'Light' }).click()
  await expect(page.locator('html')).not.toHaveClass(/dark/)
  await lightCtx.close()

  // --- Mobile session ---
  const mobileCtx = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'en-US', colorScheme: 'light', isMobile: true, hasTouch: true })
  const mobile = await mobileCtx.newPage()
  await login(mobile, info)
  await expect(mobile.getByRole('button', { name: new RegExp(`${info.owner}/${info.repos.main}`) }).first()).toBeVisible()
  await settle(mobile)
  await shot(mobile, 'dashboard-mobile.png')
  await openRepo(mobile, info)
  await shot(mobile, 'repo-code-mobile.png')
  await mobile.goto(uiPath(info, '/'))
  await expect(mobile.getByRole('button', { name: new RegExp(`${info.owner}/${info.repos.main}`) }).first()).toBeVisible()
  await expect(mobile.getByRole('button', { name: 'Open navigation menu' })).toBeVisible()
  await mobile.getByRole('button', { name: 'Open navigation menu' }).click()
  await expect(mobile.getByRole('dialog')).toBeVisible()
  await settle(mobile)
  await shot(mobile, 'navigation-mobile.png')
  await mobileCtx.close()

  // --- Simplified Chinese desktop ---
  const zhCtx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US', colorScheme: 'light' })
  await zhCtx.addInitScript(() => {
    try {
      localStorage.setItem('gitol.lang', 'zh-CN')
    } catch {
      // ignore
    }
  })
  const zh = await zhCtx.newPage()
  await login(zh, info)
  await expect(zh.getByRole('heading', { level: 1, name: '仓库' })).toBeVisible()
  await settle(zh)
  await shot(zh, 'dashboard-zh-CN.png')
  await openRepo(zh, info)
  await shot(zh, 'repo-code-zh-CN.png')
  await zhCtx.close()
})

// Keep the Browser type import referenced for TS tooling.
export type _Browser = Browser
