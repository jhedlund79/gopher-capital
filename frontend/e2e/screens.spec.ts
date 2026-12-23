import { test } from '@playwright/test'

import { mockApi } from './mockApi'

// Not part of the smoke suite: run with SCREENS=dir to capture page screenshots.
const dir = process.env.SCREENS
const scale = Number(process.env.SCREENS_SCALE ?? 1)
test.skip(!dir, 'set SCREENS to capture screenshots')
test.use({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: scale })

/** Every page, and every tab a page has. */
const pages = [
  ['overview', '/'], ['trading', '/#/trading'], ['journal', '/#/journal?trade=5'], ['performance', '/#/performance'], ['performance-run', '/#/performance?tab=run'],
  ['reports', '/#/reports'], ['reports-daily', '/#/reports?tab=daily'],
  ['longterm', '/#/longterm'], ['longterm-portfolio', '/#/longterm?tab=portfolio'], ['longterm-backtest', '/#/longterm?tab=backtest'], ['longterm-settings', '/#/longterm?tab=settings'],
  ['portfolios', '/#/portfolios'], ['monthly-investing', '/#/monthly-investing'], ['rsu', '/#/rsu'], ['rsu-plan', '/#/rsu?tab=plan'], ['scanner', '/#/scanner'], ['backtest', '/#/backtest'],
  ['daily', '/#/daily?tab=backtest'], ['daily-paper', '/#/daily?tab=paper'],
  ['autopilot', '/#/autopilot'], ['autopilot-guardrails', '/#/autopilot?tab=guardrails'], ['lab', '/#/lab'],
  ['ai', '/#/ai'], ['ai-models', '/#/ai?tab=models'],
  ['controls', '/#/controls'], ['controls-limits', '/#/controls?tab=limits'], ['controls-filters', '/#/controls?tab=filters'],
  ['controls-safeguards', '/#/controls?tab=safeguards'], ['controls-costs', '/#/controls?tab=costs'],
  ['real-money', '/#/real-money'], ['activity', '/#/activity'],
  ['settings', '/#/settings'], ['settings-strategies', '/#/settings?tab=strategies'], ['settings-ai', '/#/settings?tab=ai'],
  ['settings-alerts', '/#/settings?tab=alerts'], ['settings-system', '/#/settings?tab=system'],
] as const

for (const scheme of ['light', 'dark'] as const) {
  for (const [name, path] of pages) {
    test(`${scheme} ${name}`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await mockApi(page)
      await page.addInitScript(() => localStorage.setItem('gopher-capital.rsuPlan', JSON.stringify({ long: '15', short: '24', niit: 'no', stateLong: '3', stateShort: '4' })))
      await page.goto(path)
      await page.waitForTimeout(1200)
      await page.screenshot({ path: `${dir}/${scheme}-${name}.png`, fullPage: true })
    })
  }
}
