import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { E2EInfo } from './fixtures'

const EMPTY_GITCONFIG = path.join(os.tmpdir(), 'gitol-e2e-empty.gitconfig')

function gitEnv(dir: string, date: string): NodeJS.ProcessEnv {
  if (!fs.existsSync(EMPTY_GITCONFIG)) {
    fs.writeFileSync(EMPTY_GITCONFIG, '[init]\n\tdefaultBranch = main\n[core]\n\tautocrlf = false\n')
  }
  return {
    PATH: process.env.PATH,
    HOME: dir,
    GIT_CONFIG_GLOBAL: EMPTY_GITCONFIG,
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_TERMINAL_PROMPT: '0',
    GIT_AUTHOR_NAME: 'Playwright Tester',
    GIT_AUTHOR_EMAIL: 'playwright@gitol.test',
    GIT_COMMITTER_NAME: 'Playwright Tester',
    GIT_COMMITTER_EMAIL: 'playwright@gitol.test',
    GIT_AUTHOR_DATE: date,
    GIT_COMMITTER_DATE: date,
  }
}

export function git(dir: string, args: string[], date = '2026-12-27T10:00:00Z'): string {
  return execFileSync('git', ['-c', 'credential.helper=', ...args], {
    cwd: dir,
    env: gitEnv(dir, date),
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  }).trim()
}

export function cloneURLFor(info: E2EInfo, repo: string): string {
  const host = info.base_url.replace(/^http:\/\//, '')
  return `http://${info.owner}:${info.pat}@${host}/${info.owner}/${repo}.git`
}

/**
 * Initializes a local git repository, writes files, commits and pushes to the
 * given GitOL repository over Smart HTTP using a real PAT.
 */
export function seedPush(info: E2EInfo, repo: string, files: Record<string, string>, message: string, date = '2026-12-27T10:00:00Z'): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'gitol-e2e-work-'))
  try {
    git(dir, ['init', '-q', '-b', 'main'], date)
    for (const [rel, content] of Object.entries(files)) {
      const full = path.join(dir, rel)
      fs.mkdirSync(path.dirname(full), { recursive: true })
      fs.writeFileSync(full, content)
    }
    git(dir, ['add', '-A'], date)
    git(dir, ['commit', '-q', '-m', message], date)
    git(dir, ['remote', 'add', 'origin', cloneURLFor(info, repo)], date)
    git(dir, ['push', '-q', '-u', 'origin', 'main'], date)
    return git(dir, ['rev-parse', 'HEAD'], date)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
}

/** Commits and pushes an additional change to an existing clone of the repo. */
export function pushChange(info: E2EInfo, repo: string, files: Record<string, string>, message: string, date = '2026-12-27T11:00:00Z'): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'gitol-e2e-work-'))
  try {
    git(dir, ['clone', '-q', cloneURLFor(info, repo), '.'], date)
    for (const [rel, content] of Object.entries(files)) {
      const full = path.join(dir, rel)
      fs.mkdirSync(path.dirname(full), { recursive: true })
      fs.writeFileSync(full, content)
    }
    git(dir, ['add', '-A'], date)
    git(dir, ['commit', '-q', '-m', message], date)
    git(dir, ['push', '-q', 'origin', 'main'], date)
    return git(dir, ['rev-parse', 'HEAD'], date)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
}
