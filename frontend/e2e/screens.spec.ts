import { test } from '@playwright/test'

import { mockApi } from './mockApi'

// Not part of the smoke suite: run with SCREENS=dir to capture page screenshots.
const dir = process.env.SCREENS
const scale = Number(process.env.SCREENS_SCALE ?? 1)
test.skip(!dir, 'set SCREENS to capture screenshots')
test.use({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: scale })

for (const scheme of ['light', 'dark'] as const) {
  for (const [name, path] of [['overview', '/'], ['trading', '/#/trading'], ['scanner', '/#/scanner'], ['backtest', '/#/backtest'], ['longterm', '/#/longterm'], ['daily', '/#/daily'], ['rsu', '/#/rsu'], ['portfolios', '/#/portfolios'], ['lab', '/#/lab'], ['ai', '/#/ai'], ['ai-models', '/#/ai-models'], ['autopilot', '/#/autopilot'], ['controls', '/#/controls'], ['performance', '/#/performance'], ['journal', '/#/journal?trade=5'], ['reports', '/#/reports'], ['activity', '/#/activity'], ['settings', '/#/settings']]) {
    test(`${scheme} ${name}`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await mockApi(page)
      await page.goto(path)
      await page.waitForTimeout(1200)
      await page.screenshot({ path: `${dir}/${scheme}-${name}.png`, fullPage: true })
    })
  }
}
