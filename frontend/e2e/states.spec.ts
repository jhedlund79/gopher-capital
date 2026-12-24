import { expect, test, type Page } from '@playwright/test'

import { emptyInstall } from './emptyMocks'
import { mockApi } from './mockApi'
import { setupStatus } from './setupMocks'

// Every page must show a clear loading, empty and error state (never a
// blank area or a raw crash). Screenshots with SCREENS=dir.
const dir = process.env.SCREENS
test.use({ viewport: { width: 1440, height: 1000 } })

const pages = [['overview', '/'], ['trading', '/#/trading'], ['scanner', '/#/scanner'], ['backtest', '/#/backtest'], ['ai', '/#/ai'],
  ['controls', '/#/controls'], ['performance', '/#/performance'], ['performance-run', '/#/performance?tab=run'], ['journal', '/#/journal'], ['reports', '/#/reports'], ['activity', '/#/activity'],
  ['settings', '/#/settings']] as const

const keep = (p: string) => p === '/health' || p === '/auth/local-token' || p === '/setup/status'

/** Every data endpoint fails with a 500 (health stays up). */
async function failingApi(page: Page) {
  await mockApi(page)
  await page.route('**/api/v1/**', (route) => {
    const p = new URL(route.request().url()).pathname.replace('/api/v1', '')
    if (keep(p)) return route.fallback()
    return route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'database is locked' }) })
  })
}

/** A brand-new install: no session, no trades, nothing recorded yet. */
async function emptyApi(page: Page) {
  await mockApi(page)
  await page.route('**/api/v1/**', (route) => {
    const p = new URL(route.request().url()).pathname.replace('/api/v1', '')
    if (p === '/setup/status') return route.fulfill({ contentType: 'application/json', body: JSON.stringify(setupStatus()) })
    const r = emptyInstall[p]
    if (r) return route.fulfill({ status: r.status, contentType: 'application/json', body: JSON.stringify(r.body) })
    return route.fallback()
  })
}

for (const [variant, setup] of [['error', failingApi], ['empty', emptyApi]] as const) {
  for (const [name, path] of pages) {
    test(`${variant} ${name}`, async ({ page }) => {
      const errors: string[] = []
      page.on('pageerror', (e) => errors.push(e.message))
      await setup(page)
      await page.goto(path)
      await page.waitForTimeout(1200)
      if (dir) await page.screenshot({ path: `${dir}/${variant}-${name}.png`, fullPage: true })
      expect(errors, 'uncaught errors').toEqual([])
      await expect(page.locator('main, [data-slot=sidebar-inset]').first()).not.toBeEmpty()
    })
  }
}
