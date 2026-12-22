import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'
import { liveDryRunView, readiness, safeguardsView } from './safeguardsMocks'

// Safeguards UI: kill switch and safeguards on Risk & controls, live readiness on
// Real money, unattended health in Settings, and the PAPER mode badge. SCREENS=dir also captures screenshots.
const dir = process.env.SCREENS
test.use({ viewport: { width: 1440, height: 1000 } })
test.beforeEach(async ({ page }) => mockApi(page))

test('controls page shows the kill switch', async ({ page }) => {
  await page.goto('/#/controls')
  const ks = page.getByTestId('kill-switch')
  await expect(ks).toContainText('Kill switch off')
  await expect(ks.getByRole('button', { name: 'Engage kill switch' })).toBeEnabled()
  await ks.getByRole('button', { name: 'Engage kill switch' }).click()
  await expect(page.getByRole('dialog')).toContainText('Engage the kill switch?')
  if (dir) await page.screenshot({ path: `${dir}/kill-switch-dialog.png` })
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  if (dir) await page.screenshot({ path: `${dir}/controls.png`, fullPage: true })
})

test('safeguards tab and the live-readiness checklist', async ({ page }) => {
  await page.goto('/#/controls?tab=safeguards')
  const card = page.getByTestId('safeguards-card')
  await expect(card.getByTestId('reconcile-state')).toHaveText('Clean')
  await expect(card.getByText('Buying power')).toBeVisible()
  if (dir) await card.screenshot({ path: `${dir}/safeguards-card.png` })
  await page.goto('/#/real-money')
  await expect(page.getByTestId('live-status')).toHaveText('LOCKED')
  const ready = page.getByTestId('live-readiness')
  await expect(ready.getByText('3 of 7 requirements met')).toBeVisible()
  await expect(ready.getByText('All needed to arm')).toBeVisible()
  if (dir) await ready.screenshot({ path: `${dir}/live-readiness.png` })
})

test('loss limits, unattended-operation health and fill calibration', async ({ page }) => {
  await page.goto('/#/controls?tab=safeguards')
  await expect(page.getByTestId('loss-limits')).toContainText('Within limits')
  await expect(page.getByTestId('protective-stops')).toContainText('Off')
  await page.goto('/#/controls?tab=costs')
  await expect(page.getByTestId('calibration')).toContainText('Collecting')
  await page.goto('/#/settings?tab=system')
  const ops = page.getByTestId('ops-card')
  await expect(ops.getByTestId('ops-health')).toHaveText('Healthy')
  await expect(ops.getByText('Phone kill switch')).toBeVisible()
  if (dir) await ops.screenshot({ path: `${dir}/ops-card.png` })
})

test('paper broker: PAPER badge, engaged kill switch and a reconciliation halt', async ({ page }) => {
  await page.route('**/api/v1/health', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify({
    status: 'ok', version: 'dev', time: '2026-12-21T17:00:00Z', database: 'ok', schema_version: 16, trading_mode: 'paper', live_trading_enabled: false }) }))
  await page.route('**/api/v1/safeguards', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify({
    ...safeguardsView, broker: 'alpaca_paper', trading_mode: 'paper',
    kill_switch: { engaged: true, reason: 'unexpected fills', source: 'cli', flattened: false, at: '2026-12-21T15:00:00Z' },
    reconciliation: { halted: true, problems: ['AAPL: local 2 shares, broker 3 shares'], broker: 'alpaca_paper', mismatch_streak: 2,
      checked_at: '2026-12-21T15:04:00Z', halted_at: '2026-12-21T15:03:00Z' },
    account: { ...safeguardsView.account, source: 'alpaca_paper' },
  }) }))
  await page.route('**/api/v1/safeguards/readiness', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify(readiness) }))
  await page.goto('/#/controls')
  await expect(page.getByTestId('mode-badge')).toContainText('PAPER')
  await expect(page.getByTestId('kill-switch')).toContainText('Kill switch engaged')
  await expect(page.getByTestId('kill-switch').getByRole('button', { name: 'Release' })).toBeVisible()
  await page.getByRole('tab', { name: 'Safeguards' }).click()
  const card = page.getByTestId('safeguards-card')
  await expect(card.getByText('ALPACA PAPER', { exact: true })).toBeVisible()
  await expect(card.getByTestId('reconcile-state')).toHaveText('Halted')
  if (dir) {
    await card.screenshot({ path: `${dir}/safeguards-paper-halted.png` })
    await page.locator('header').first().screenshot({ path: `${dir}/header-paper.png` })
  }
})

test('live dry run: badge, real-money card and logged orders', async ({ page }) => {
  await page.route('**/api/v1/health', (r) =>
    r.fulfill({ contentType: 'application/json', body: JSON.stringify({ status: 'ok', version: 'test', time: '2026-12-21T15:00:00Z',
      database: 'ok', schema_version: 17, trading_mode: 'live', live_trading_enabled: true, live_dry_run: true }) }))
  await page.route('**/api/v1/live', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify(liveDryRunView) }))
  await page.goto('/#/real-money')
  await expect(page.getByTestId('mode-badge')).toContainText(/DRY/)
  const card = page.getByTestId('live-trading')
  await expect(card.getByTestId('live-status')).toHaveText('DRY RUN')
  await expect(card.getByTestId('live-dry-run-orders')).toContainText('268.40')
  await expect(card.getByTestId('live-arm')).toBeDisabled()
  if (dir) await card.screenshot({ path: `${dir}/live-trading-card.png` })
})
