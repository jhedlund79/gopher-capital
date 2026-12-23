import { expect, test } from '@playwright/test'

import { simView } from '../src/test/fixtures'
import { emptyInstall } from './emptyMocks'
import { mockApi } from './mockApi'
import { monthlyInvesting } from './researchMocks'
import { liveDryRunView } from './safeguardsMocks'

test.beforeEach(async ({ page }) => mockApi(page))

test('daily strategy page compares the rules and shows the paper run', async ({ page }) => {
  await page.goto('/#/daily') // opens on the paper run while one is active
  await expect(page.getByTestId('daily-paper')).toContainText('Running')
  await page.getByRole('tab', { name: 'Backtest' }).click()
  await expect(page.getByTestId('daily-summary')).toContainText('Hold SPY')
  await expect(page.getByRole('row', { name: /after real-time data/ })).toBeVisible()
  await expect(page.locator('[data-testid=compare-chart] canvas').first()).toBeVisible()
})

test('company stock page lists vests and opens the add form', async ({ page }) => {
  await page.goto('/#/rsu')
  await expect(page.getByTestId('rsu-lots')).toContainText('Long-term from Feb 3, 2027')
  await expect(page.getByTestId('rsu-upcoming')).toContainText('Feb 1, 2027')
  await page.getByRole('button', { name: 'Add vest' }).click()
  await expect(page.getByRole('dialog').getByLabel('Vest date')).toBeVisible()
})

test('sale planner estimates tax once the rates are chosen', async ({ page }) => {
  await page.goto('/#/rsu')
  await page.getByRole('tab', { name: 'Sale planner' }).click()
  const result = page.getByTestId('rsu-plan-result')
  await expect(result).toContainText('Choose your tax rates')
  for (const [label, option] of [['Federal rate on long-term gains', '15%'], ['Federal income tax bracket', '24%'], ['3.8% net investment income tax', 'Does not apply']]) {
    await page.getByLabel(label).click()
    await page.getByRole('option', { name: option, exact: true }).click()
  }
  await expect(result).toContainText('of the sale')
  await expect(page.getByTestId('rsu-compare')).toContainText('Moving comes out ahead if AXP grows less than')
  await page.getByRole('button', { name: 'Which rates are mine?' }).click()
  await expect(page.getByTestId('rsu-limits')).toContainText('$98,900')
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
})

test('paper portfolios compare with SPY and test a mix on past prices', async ({ page }) => {
  await page.goto('/#/portfolios')
  await expect(page.getByTestId('portfolio-list')).toContainText('Fast growers')
  await page.getByRole('button', { name: 'Fast growers' }).click()
  await expect(page.getByTestId('holdings')).toContainText('NVDA')
  await page.getByRole('button', { name: 'New portfolio' }).click()
  await page.getByLabel('Start from').click()
  await page.getByRole('option', { name: /Whole market/ }).click()
  await expect(page.getByTestId('mix-total')).toHaveText('100% invested')
  await page.getByRole('button', { name: 'Test on past prices' }).click()
  await expect(page.getByTestId('mix-simulation')).toContainText('Hold SPY')
  if (process.env.SCREENS) {
    await page.setViewportSize({ width: 1440, height: 2400 })
    await page.getByTestId('portfolio-builder').screenshot({ path: `${process.env.SCREENS}/portfolio-builder.png` })
  }
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  if (process.env.SCREENS) await page.getByTestId('portfolio-builder').screenshot({ path: `${process.env.SCREENS}/portfolio-builder-phone.png` })
})

test('buy recommendations show their reasons and fill in a paper portfolio', async ({ page }) => {
  await page.goto('/#/longterm')
  const card = page.getByTestId('recommendations')
  await expect(card).toContainText('8 to buy, 2 to watch')
  await expect(page.getByTestId('rec-GE')).toContainText('Watch')
  if (process.env.SCREENS) {
    await page.setViewportSize({ width: 1440, height: 2400 })
    for (const scheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: scheme })
      await card.screenshot({ path: `${process.env.SCREENS}/recommendations-${scheme}.png` })
    }
  }
  await page.getByRole('button', { name: 'Paper trade all 8' }).click()
  await expect(page.getByLabel('Ticker 1', { exact: true })).toHaveValue('NVDA')
  await expect(page.getByTestId('mix-total')).toHaveText('100% invested')
})

test('buy now on paper, and on the live account once it is armed', async ({ page }) => {
  const shot = async (name: string) => {
    if (!process.env.SCREENS) return
    await page.waitForTimeout(400) // the dialog fades in
    await page.screenshot({ path: `${process.env.SCREENS}/${name}.png` })
  }
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto('/#/portfolios')
  await page.getByTestId('portfolio-detail').getByRole('button', { name: 'Buy', exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText('right away at the current price')
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Buy now' })).toBeVisible()
  await page.getByLabel('Ticker').fill('ARKK')
  await page.getByLabel('Amount ($)').fill('250')
  await shot('buy-now-paper')
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByTestId('waiting-orders').getByRole('button', { name: 'Buy now' })).toBeVisible()
  await page.getByTestId('portfolio-detail').scrollIntoViewIfNeeded()
  await shot('buy-now-waiting')

  await page.goto('/#/trading')
  await expect(page.getByTestId('live-buy')).toContainText('LOCKED')
  await shot('buy-now-live-locked')
  await page.route('**/api/v1/live', (r) => r.fulfill({ json: { ...liveDryRunView, dry_run: false, blockers: [], dry_run_orders: [], state: { armed: true, cap_cents: 10_000, armed_at: '2026-12-21T15:00:00Z' } } }))
  await page.route('**/api/v1/simulation', (r) => r.fulfill({ json: { ...simView, market_open: true, valuation: { ...simView.valuation, positions: [
    { symbol: 'KO', qty: 0.7, cost_basis_cents: 5_000, opened_at: '2026-12-21T15:00:00Z', mark: 71.2, mark_source: 'quote', market_value_cents: 5_085, unrealized_pnl_cents: 85, manual: true },
  ] } } }))
  await page.reload()
  await expect(page.getByTestId('live-holdings')).toContainText('KO')
  await shot('buy-now-live-armed')
  await page.getByTestId('live-buy').getByRole('button', { name: 'Buy now' }).click()
  await page.getByLabel('Ticker').fill('ARKK')
  await page.getByLabel('Amount ($)').fill('40')
  await expect(page.getByRole('button', { name: 'Buy $40.00 of ARKK' })).toBeEnabled()
  await shot('buy-now-live-dialog')
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
})

test('company stock page fits a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  for (const path of ['/#/rsu', '/#/daily?tab=backtest', '/#/portfolios', '/#/longterm']) {
    await page.goto(path)
    await expect(page.getByTestId({ '/#/rsu': 'rsu-lots', '/#/daily?tab=backtest': 'daily-summary', '/#/portfolios': 'portfolio-detail', '/#/longterm': 'recommendations' }[path]!)).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  }
})

test('scoreboard is the first thing on Performance and links to each strategy', async ({ page }) => {
  await page.goto('/#/performance')
  await expect(page.getByTestId('score-runs')).toContainText('not by more than luck explains')
  await expect(page.getByText('30 days is too short to prove that a strategy works')).toBeVisible()
  await page.getByTestId('score-test-trend').getByRole('link').click()
  await expect(page.getByTestId('daily-summary')).toBeVisible()
  await page.goto('/#/performance')
  await page.getByRole('tab', { name: 'Trading run' }).click()
  await expect(page.getByText('Profit factor')).toBeVisible()
})

test('reports page has the monthly report', async ({ page }) => {
  await page.goto('/#/reports')
  await page.getByRole('tab', { name: 'Monthly' }).click()
  await expect(page.getByTestId('monthly-reports')).toContainText('November 2026 report')
  if (process.env.SCREENS) await page.screenshot({ path: `${process.env.SCREENS}/monthly.png` })
})

test('a second monthly plan is saved once, next to the first, and Buy now shows what it buys', async ({ page }) => {
  const { mixes } = emptyInstall['/autoinvest'].body as { mixes: unknown } // the app's own list
  const [market] = monthlyInvesting.plans
  let view = { ...monthlyInvesting, mixes, mode: 'paper', plans: [market] } as Record<string, unknown>
  const saves: { name: string; holdings: { symbol: string }[] }[] = []
  await page.route('**/api/v1/autoinvest', (route) => route.fulfill({ json: view }))
  await page.route('**/api/v1/autoinvest/plan', (route) => {
    const plan = route.request().postDataJSON()
    saves.push(plan)
    const next_parts = plan.holdings.map((h: { symbol: string; weight_bps: number }) => ({ symbol: h.symbol, amount_cents: (plan.amount_cents * h.weight_bps) / 10_000, spent_cents: 0 }))
    view = { ...view, plans: [market, { ...plan, id: 2, value_cents: 0, cost_cents: 0, test: null, month_bought: false, next_parts }] }
    return route.fulfill({ json: view })
  })
  await page.goto('/#/monthly-investing')
  await page.getByRole('button', { name: 'Add plan' }).click()
  const what = page.getByLabel('What to buy')
  await what.click()
  await page.getByRole('option', { name: 'Whole market' }).click()
  await expect(page.getByLabel('Plan name')).toHaveValue('Whole market 2')
  await what.click()
  await page.getByRole('option', { name: 'S&P 500' }).click()
  await expect(page.getByLabel('Plan name')).toHaveValue('S&P 500')
  await page.getByRole('button', { name: 'Save plan' }).click()
  await expect(page.getByTestId('monthly-plans')).toContainText('Saved: S&P 500, $100.00 a month in SPY.')
  await expect(page.getByTestId('monthly-plan-row')).toHaveCount(2)
  await page.waitForTimeout(1500)
  expect(saves.map((s) => [s.name, ...s.holdings.map((h) => h.symbol)])).toEqual([['S&P 500', 'SPY']])
  await page.getByTestId('monthly-plan-row').filter({ hasText: 'in SPY' }).getByRole('button', { name: 'Buy now' }).click()
  await expect(page.getByRole('dialog')).toContainText('Buy S&P 500 now?')
  await expect(page.getByTestId('monthly-buy-list')).toHaveText(/^SPYabout \$100.00$/)
})
