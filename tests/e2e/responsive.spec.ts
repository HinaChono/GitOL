import type { Page } from '@playwright/test'
import { expect, repoPath, test, uiPath, type E2EInfo } from './fixtures'

const VIEWPORTS = [
  { name: '320x568', width: 320, height: 568 },
  { name: '375x667', width: 375, height: 667 },
  { name: '390x844', width: 390, height: 844 },
  { name: '768x1024', width: 768, height: 1024 },
  { name: '1024x768', width: 1024, height: 768 },
  { name: '1440x900', width: 1440, height: 900 },
  { name: '1920x1080', width: 1920, height: 1080 },
  { name: '2560x1440', width: 2560, height: 1440 },
]

async function expectNoOverflow(page: Page, label: string) {
  const sizes = await page.evaluate(() => ({
    doc: document.documentElement.scrollWidth,
    body: document.body.scrollWidth,
    win: window.innerWidth,
  }))
  expect(sizes.doc, `${label}: documentElement.scrollWidth ${sizes.doc} > viewport ${sizes.win}`).toBeLessThanOrEqual(sizes.win + 1)
  expect(sizes.body, `${label}: body.scrollWidth ${sizes.body} > viewport ${sizes.win}`).toBeLessThanOrEqual(sizes.win + 1)
}

async function mainCommitSha(page: Page, info: E2EInfo): Promise<string> {
  const res = await page.request.get(
    `${info.base_url}/api/v1/repos/${info.owner}/${info.repos.main}/commits?ref=main&limit=1`,
  )
  expect(res.ok()).toBeTruthy()
  const body = (await res.json()) as { items: { sha: string }[] }
  return body.items[0].sha
}

function waitFor(route: string): (page: Page, info: E2EInfo) => Promise<void> {
  if (route === '/') {
    return async (page, info) => {
      await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()
      const repoRow = page.getByRole('link', { name: new RegExp(`${info.owner}/${info.repos.main}`) }).or(
        page.getByRole('button', { name: new RegExp(`${info.owner}/${info.repos.main}`) }),
      ).first()
      await expect(repoRow).toBeVisible()
    }
  }
  if (route === '/storages') {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 1, name: 'Storage connections' })).toBeVisible()
      await expect(page.getByRole('heading', { name: 'Home NAS (demo)' })).toBeVisible()
    }
  }
  if (route === '/tokens') {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 1, name: 'Access tokens' })).toBeVisible()
      await expect(page.getByText('e2e-fixture')).toBeVisible()
    }
  }
  if (route === '/system') {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
      await expect(page.getByRole('heading', { name: 'Post-quantum cryptography' })).toBeVisible()
      await expect(page.getByText('GitOL version')).toBeVisible()
    }
  }
  if (route === '/repos/new') {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 1, name: 'Create a repository' })).toBeVisible()
      await expect(page.locator('#repo-owner')).toBeVisible()
      await expect(page.getByRole('button', { name: /Home NAS \(demo\)/ })).toBeVisible()
    }
  }
  if (route.includes('path=internal')) {
    return async (page) => {
      await expect(page.locator('.code-surface code.hljs')).toContainText('package sync')
      await expect(page.locator('.code-surface')).toBeVisible()
    }
  }
  if (route.includes('path=cmd/aurora')) {
    return async (page) => {
      await expect(page.getByRole('table').getByRole('button', { name: 'main.go', exact: true })).toBeVisible()
    }
  }
  if (route.includes('/commits/')) {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 2, name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
      await expect(page.getByText(/files changed/)).toBeVisible()
      await expect(page.locator('[data-diff-line="add"]').first()).toBeVisible()
    }
  }
  if (route.endsWith('/commits')) {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 2, name: 'Commits' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'docs: polish README for the v0.0.1 release' })).toBeVisible()
    }
  }
  if (route.endsWith('/branches')) {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 2, name: 'Branches' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'feature/sync-engine' })).toBeVisible()
    }
  }
  if (route.endsWith('/tags')) {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 2, name: 'Tags' })).toBeVisible()
      await expect(page.getByText('v0.0.1', { exact: true }).filter({ visible: true }).first()).toBeVisible()
    }
  }
  if (route.endsWith('/settings')) {
    return async (page) => {
      await expect(page.getByRole('heading', { level: 2, name: 'Repository settings' })).toBeVisible()
      await expect(page.locator('#settings-description')).toBeVisible()
      await expect(page.locator('#settings-owner')).toBeVisible()
    }
  }
  if (route.endsWith('/scratch')) {
    return async (page) => {
      await expect(page.getByRole('heading', { name: 'This repository is empty' })).toBeVisible()
    }
  }
  if (route.includes('path=README.md')) {
    return async (page) => {
      await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
      await expect(page.getByRole('tab', { name: 'Preview' })).toHaveAttribute('aria-selected', 'true')
    }
  }
  if (route.endsWith('/dotfiles')) {
    return async (page) => {
      await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'dotfiles' })).toBeVisible()
      await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
    }
  }
  // Repository code landing page.
  return async (page) => {
    await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
    await expect(page.locator('.markdown-body img').first()).toBeVisible()
    await expect(page.getByRole('table').getByRole('button', { name: 'README.md', exact: true })).toBeVisible()
  }
}

function checkDialogWithinViewport(box: { x: number; y: number; width: number; height: number } | null, width: number, height: number, label: string) {
  expect(box, `${label}: dialog has no bounding box`).not.toBeNull()
  if (!box) return
  expect(box.x, `${label}: dialog left`).toBeGreaterThanOrEqual(-1)
  expect(box.y, `${label}: dialog top`).toBeGreaterThanOrEqual(-1)
  expect(box.x + box.width, `${label}: dialog right`).toBeLessThanOrEqual(width + 1)
  expect(box.y + box.height, `${label}: dialog bottom`).toBeLessThanOrEqual(height + 1)
}

test.describe('responsive layout', () => {
  for (const vp of VIEWPORTS) {
    test(`${vp.name}: logged-out and authenticated pages fit without horizontal overflow`, async ({ browser, info }) => {
      const context = await browser.newContext({
        viewport: { width: vp.width, height: vp.height },
        locale: 'en-US',
        colorScheme: 'light',
      })
      const page = await context.newPage()
      try {
        // Login page (guest).
        await page.goto(uiPath(info, '/login'))
        await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
        await expectNoOverflow(page, `${vp.name} /login`)

        // Sign in.
        await page.locator('#login-password').fill(info.admin_password)
        await page.locator('form button[type="submit"]').click()
        await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui')
        await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()

        // Navigation shell: sheet menu below md, centered top nav at md and up.
        const menuButton = page.getByRole('button', { name: 'Open navigation menu' })
        const headerNav = page.locator('header nav')
        if (vp.width < 768) {
          await expect(menuButton).toBeVisible()
          await expect(headerNav).toBeHidden()
        } else {
          await expect(menuButton).toBeHidden()
          await expect(headerNav).toBeVisible()
        }

        const sha = await mainCommitSha(page, info)
        const base = repoPath(info, info.repos.main)
        // Core routes run at every viewport. Mid-size and desktop viewports
        // additionally cover the secondary pages to keep the suite fast.
        const fullMatrix = [390, 768, 1440, 1920].includes(vp.width)
        const routes = [
          '/',
          base,
          `${base}?path=internal%2Fsync%2Fengine.go`,
          `${base}/commits`,
          `${base}/settings`,
          repoPath(info, info.repos.empty),
          '/repos/new',
          '/storages',
          '/tokens',
          '/system',
          ...(fullMatrix
            ? [
                `${base}?path=README.md`,
                `${base}?path=cmd/aurora`,
                `${base}/commits/${sha}`,
                `${base}/branches`,
                `${base}/tags`,
                repoPath(info, info.repos.small),
              ]
            : []),
        ]

        for (const route of routes) {
          await page.goto(uiPath(info, route))
          await waitFor(route)(page, info)
          await expect(page.locator('main')).toBeVisible()
          await expectNoOverflow(page, `${vp.name} ${route}`)
        }

        // Deep-link reload on a repo file keeps the route (SPA history fallback).
        await page.goto(uiPath(info, `${base}?path=internal%2Fsync%2Fengine.go`))
        await expect(page.locator('.code-surface code.hljs')).toContainText('package sync')

        if (vp.width < 1024) {
          // Mobile file tree is reachable through a Sheet.
          await page.goto(uiPath(info, base))
          await waitFor(base)(page, info)
          await page.getByRole('button', { name: 'Browse files' }).click()
          const sheet = page.getByRole('dialog')
          await expect(sheet).toBeVisible()
          await expect(sheet.getByRole('link', { name: /README\.md/ })).toBeVisible()
          await page.keyboard.press('Escape')
          await expect(sheet).toBeHidden()
        }

        if (vp.width <= 390) {
          // Clone dialog fits a phone viewport.
          await page.goto(uiPath(info, base))
          await waitFor(base)(page, info)
          await page.getByRole('button', { name: 'Clone', exact: true }).click()
          const cloneDialog = page.getByRole('dialog')
          await expect(cloneDialog.getByRole('heading', { name: 'Clone this repository' })).toBeVisible()
          await expectNoOverflow(page, `${vp.name} clone dialog`)
          checkDialogWithinViewport(await cloneDialog.boundingBox(), vp.width, vp.height, `${vp.name} clone dialog`)
          await page.keyboard.press('Escape')
          await expect(cloneDialog).toBeHidden()

          // Mobile sheet navigation closes after navigating.
          await page.goto(uiPath(info))
          await waitFor('/')(page, info)
          await menuButton.click()
          const navSheet = page.getByRole('dialog')
          await expect(navSheet).toBeVisible()
          await navSheet.getByRole('link', { name: 'System', exact: true }).click()
          await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
          await expect(navSheet).toBeHidden()
          await expectNoOverflow(page, `${vp.name} /system after mobile nav`)

          // Storage dialog fits a phone viewport and scrolls internally.
          await page.goto(uiPath(info, '/storages'))
          await waitFor('/storages')(page, info)
          await page.getByRole('button', { name: 'Add storage' }).first().click()
          const storageDialog = page.getByRole('dialog')
          await expect(storageDialog.getByRole('heading', { name: 'Add storage' })).toBeVisible()
          await expect(storageDialog.locator('#storage-id')).toBeVisible()
          await expectNoOverflow(page, `${vp.name} add storage dialog`)
          checkDialogWithinViewport(await storageDialog.boundingBox(), vp.width, vp.height, `${vp.name} add storage dialog`)
          await storageDialog.getByRole('button', { name: 'Cancel' }).click()
          await expect(storageDialog).toBeHidden()
        }
      } finally {
        await context.close()
      }
    })
  }
})


test('scrollbar appearance and dialog scroll lock do not shift layout', async ({ authedPage: page, info }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(uiPath(info))
  const heading = page.getByRole('heading', { level: 1, name: 'Repositories' })
  await expect(heading).toBeVisible()
  const before = await heading.boundingBox()
  await page.evaluate(() => {
    const probe = document.createElement('div')
    probe.id = 'layout-scroll-probe'
    probe.style.height = '3000px'
    document.querySelector('main')?.appendChild(probe)
    window.scrollTo(0, 0)
  })
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollHeight > window.innerHeight + 500)).toBe(true)
  const after = await heading.boundingBox()
  expect(before).not.toBeNull()
  expect(after).not.toBeNull()
  expect(Math.abs((after?.x ?? 0) - (before?.x ?? 0))).toBeLessThan(0.5)
  expect(Math.abs((after?.width ?? 0) - (before?.width ?? 0))).toBeLessThan(0.5)
  await page.evaluate(() => document.getElementById('layout-scroll-probe')?.remove())

  await page.goto(uiPath(info, '/storages'))
  await expect(page.getByRole('heading', { level: 1, name: 'Storage connections' })).toBeVisible()
  const headerBefore = await page.locator('header').boundingBox()
  await page.getByRole('button', { name: 'Add storage' }).first().click()
  await expect(page.getByRole('dialog')).toBeVisible()
  const headerAfter = await page.locator('header').boundingBox()
  expect(headerBefore).not.toBeNull()
  expect(headerAfter).not.toBeNull()
  expect(Math.abs((headerAfter?.x ?? 0) - (headerBefore?.x ?? 0))).toBeLessThan(0.5)
  expect(Math.abs((headerAfter?.width ?? 0) - (headerBefore?.width ?? 0))).toBeLessThan(0.5)
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toBeHidden()
})

for (const vp of [
  { name: '390x844', width: 390, height: 844 },
  { name: '1440x900', width: 1440, height: 900 },
]) {
  test(`zh-CN at ${vp.name}: localized pages fit without overflow`, async ({ browser, info }) => {
    const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'en-US' })
    await context.addInitScript(() => {
      try {
        localStorage.setItem('gitol.lang', 'zh-CN')
      } catch {
        // ignore
      }
    })
    const page = await context.newPage()
    try {
      await page.goto(uiPath(info, '/login'))
      await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible()
      await page.locator('#login-password').fill(info.admin_password)
      await page.locator('form button[type="submit"]').click()
      await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui')
      await expect(page.getByRole('heading', { level: 1, name: '仓库' })).toBeVisible()
      await expectNoOverflow(page, `zh ${vp.name} /`)

      const base = repoPath(info, info.repos.main)
      for (const [route, check] of [
        [base, async () => {
          await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
        }],
        [`${base}/commits`, async () => {
          await expect(page.getByRole('heading', { level: 2, name: '提交历史' })).toBeVisible()
        }],
        [`${base}/settings`, async () => {
          await expect(page.getByRole('heading', { level: 2, name: '仓库设置' })).toBeVisible()
        }],
        ['/storages', async () => {
          await expect(page.getByRole('heading', { level: 1, name: '存储连接' })).toBeVisible()
        }],
        ['/tokens', async () => {
          await expect(page.getByRole('heading', { level: 1, name: '访问令牌' })).toBeVisible()
        }],
        ['/system', async () => {
          await expect(page.getByRole('heading', { level: 1, name: '系统' })).toBeVisible()
        }],
      ] as [string, () => Promise<void>][]) {
        await page.goto(uiPath(info, route))
        await check()
        await expectNoOverflow(page, `zh ${vp.name} ${route}`)
      }
    } finally {
      await context.close()
    }
  })

  test(`dark theme at ${vp.name}: repository and settings pages fit`, async ({ browser, info }) => {
    const context = await browser.newContext({
      viewport: { width: vp.width, height: vp.height },
      locale: 'en-US',
      colorScheme: 'dark',
    })
    await context.addInitScript(() => {
      try {
        localStorage.setItem('gitol.theme', 'dark')
      } catch {
        // ignore
      }
    })
    const page = await context.newPage()
    try {
      await page.goto(uiPath(info, '/login'))
      await expect(page.locator('html')).toHaveClass(/dark/)
      await expect(page.getByRole('heading', { name: 'Welcome back' })).toBeVisible()
      await expectNoOverflow(page, `dark ${vp.name} /login`)
      await page.locator('#login-password').fill(info.admin_password)
      await page.locator('form button[type="submit"]').click()
      await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui')
      await expect(page.getByRole('heading', { level: 1, name: 'Repositories' })).toBeVisible()
      await expect(page.locator('html')).toHaveClass(/dark/)
      await expectNoOverflow(page, `dark ${vp.name} /`)

      const base = repoPath(info, info.repos.main)
      await page.goto(uiPath(info, base))
      await expect(page.locator('.markdown-body').getByRole('heading', { level: 1, name: 'Aurora Notes' })).toBeVisible()
      await expectNoOverflow(page, `dark ${vp.name} ${base}`)
      await page.goto(uiPath(info, `${base}?path=internal%2Fsync%2Fengine.go`))
      await expect(page.locator('.code-surface code.hljs')).toContainText('package sync')
      await expectNoOverflow(page, `dark ${vp.name} file`)
    } finally {
      await context.close()
    }
  })
}
