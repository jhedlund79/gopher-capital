import { spawn, type ChildProcess } from 'node:child_process'
import { existsSync, mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'

import { expect, test } from '@playwright/test'

// Checks the installable app against a production build served by the Go
// server in single-process mode (the Vite dev server never registers the
// worker). Opt-in because it needs both builds:
//   make build && cd frontend && PWA=1 pnpm exec playwright test e2e/pwa.spec.ts
const root = path.resolve(import.meta.dirname, '../..')
const server = path.join(root, 'backend/bin/server')
const dist = path.join(root, 'frontend/dist')
test.skip(!process.env.PWA || !existsSync(server) || !existsSync(path.join(dist, 'sw.js')), 'set PWA=1 after make build')
test.use({ viewport: { width: 1280, height: 860 }, serviceWorkers: 'allow' })
const dir = process.env.SCREENS
const port = 8091
const base = `http://127.0.0.1:${port}`

function start(): ChildProcess {
  const tmp = mkdtempSync(path.join(tmpdir(), 'mt-pwa-'))
  return spawn(server, ['-env-file', path.join(tmp, 'none.env')], {
    env: { ...process.env, FRONTEND_DIR: dist, APP_PORT: String(port), DATABASE_PATH: path.join(tmp, 'mt.db'), BACKUP_DIR: path.join(tmp, 'bk') },
    stdio: 'ignore',
  })
}

async function waitUp(up: boolean) {
  for (let i = 0; i < 50; i++) {
    const ok = await fetch(`${base}/api/v1/health`).then((r) => r.ok, () => false)
    if (ok === up) return
    await new Promise((r) => setTimeout(r, 200))
  }
  throw new Error(`server did not become ${up ? 'reachable' : 'unreachable'}`)
}

test('manifest, icons, shell-only service worker and the offline state', async ({ page }) => {
  let proc = start()
  try {
    await waitUp(true)
    await page.goto(`${base}/`)
    const manifest = await (await page.request.get(`${base}/manifest.webmanifest`)).json()
    expect(manifest.display).toBe('standalone')
    for (const icon of manifest.icons as { src: string }[]) expect((await page.request.get(`${base}${icon.src}`)).ok()).toBe(true)

    await page.waitForFunction(async () => !!(await navigator.serviceWorker.ready).active)
    await page.reload()
    await page.waitForFunction(() => !!navigator.serviceWorker.controller)

    const cached = await page.evaluate(async () => {
      const out: string[] = []
      for (const k of await caches.keys()) for (const r of await (await caches.open(k)).keys()) out.push(new URL(r.url).pathname)
      return out
    })
    expect(cached).toContain('/')
    expect(cached.some((p) => p.startsWith('/assets/'))).toBe(true)
    expect(cached.filter((p) => p.startsWith('/api'))).toEqual([])

    // Server stopped: the cached shell still opens and says so instead of
    // showing stale data.
    proc.kill('SIGTERM')
    await waitUp(false)
    await page.reload()
    await expect(page.getByTestId('server-unreachable')).toBeVisible({ timeout: 15_000 })
    if (dir) await page.screenshot({ path: `${dir}/offline.png` })

    proc = start()
    await waitUp(true)
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(page.getByTestId('server-unreachable')).toBeHidden({ timeout: 15_000 })
  } finally {
    proc.kill('SIGTERM')
  }
})
