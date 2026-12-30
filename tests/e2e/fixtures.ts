import { test as base, expect, type Page } from '@playwright/test'
import fs from 'node:fs'
import path from 'node:path'

export interface E2EInfo {
  base_url: string
  owner: string
  storage_id: string
  admin_password: string
  pat: string
  new_storage_url: string
  attach_storage_url: string
  new_storage_user: string
  new_storage_password: string
  repos: { main: string; small: string; empty: string }
  pid: number
  data_dir: string
  seeded_at: string
}

const INFO_PATH = path.join(__dirname, '.state', 'info.json')

export function loadInfo(): E2EInfo {
  return JSON.parse(fs.readFileSync(INFO_PATH, 'utf8')) as E2EInfo
}

export function uiPath(info: E2EInfo, route = '/'): string {
  return `${info.base_url}/ui${route}`
}

export function repoPath(info: E2EInfo, name: string, sub = '', query = ''): string {
  const suffix = sub ? `/${sub}` : ''
  return `/repos/${info.owner}/${name}${suffix}${query}`
}

export async function login(page: Page, info: E2EInfo, password = info.admin_password) {
  await page.goto(uiPath(info, '/login'))
  await page.locator('#login-password').fill(password)
  await page.locator('form button[type="submit"]').click()
  await page.waitForURL((url) => url.pathname === '/ui/' || url.pathname === '/ui', { timeout: 20_000 })
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
}

/** Scroll the page to the bottom in steps so lazy content settles before screenshots. */
export async function settle(page: Page) {
  await page.evaluate(async () => {
    if (document.fonts?.ready) await document.fonts.ready
  })
  await page.waitForTimeout(150)
}

export const test = base.extend<{ info: E2EInfo; authedPage: Page }>({
  info: async ({}, use) => {
    await use(loadInfo())
  },
  authedPage: async ({ page, info }, use) => {
    await login(page, info)
    await use(page)
  },
})

export { expect }
