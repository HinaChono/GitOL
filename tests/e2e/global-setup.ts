import { execFileSync, spawn } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(__dirname, '../..')
const stateDir = path.join(__dirname, '.state')
const infoPath = path.join(stateDir, 'info.json')

export default async function globalSetup() {
  if (!fs.existsSync(path.join(root, 'web/dist/index.html'))) {
    throw new Error('web/dist is missing. Run `make build` (or `cd web && pnpm build`) before the Playwright E2E suite.')
  }
  fs.rmSync(stateDir, { recursive: true, force: true })
  fs.mkdirSync(stateDir, { recursive: true })

  const bin = path.join(os.tmpdir(), `gitol-e2ed-${process.pid}`)
  execFileSync('go', ['build', '-o', bin, './tests/tools/e2ed'], { cwd: root, stdio: 'inherit' })

  const password = crypto.randomBytes(18).toString('base64url')
  const child = spawn(bin, ['-info', infoPath, '-data-parent', os.tmpdir()], {
    cwd: root,
    env: { ...process.env, GITOL_E2E_PASSWORD: password },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  let logs = ''
  child.stdout?.on('data', (d) => { logs += String(d) })
  child.stderr?.on('data', (d) => {
    logs += String(d)
    if (process.env.GITOL_E2E_VERBOSE) process.stderr.write(String(d))
  })

  const deadline = Date.now() + 60_000
  while (!fs.existsSync(infoPath)) {
    if (child.exitCode !== null) {
      throw new Error(`e2ed exited early (code ${child.exitCode}):\n${logs}`)
    }
    if (Date.now() > deadline) {
      child.kill('SIGKILL')
      throw new Error(`timed out waiting for e2ed:\n${logs}`)
    }
    await new Promise((resolve) => setTimeout(resolve, 150))
  }

  return async () => {
    child.kill('SIGTERM')
    await Promise.race([
      new Promise((resolve) => child.once('exit', resolve)),
      new Promise((resolve) => setTimeout(resolve, 4000)),
    ])
    if (child.exitCode === null) child.kill('SIGKILL')
    try {
      const info = JSON.parse(fs.readFileSync(infoPath, 'utf8')) as { data_dir?: string }
      if (info.data_dir) fs.rmSync(info.data_dir, { recursive: true, force: true })
    } catch {
      // ignore cleanup errors
    }
    fs.rmSync(bin, { force: true })
    fs.rmSync(stateDir, { recursive: true, force: true })
  }
}
