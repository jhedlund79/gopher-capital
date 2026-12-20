import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'

test.beforeEach(async ({ page }) => mockApi(page))

test('overview shows account, chart and navigation', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByText('$1,001.90').first()).toBeVisible()
  await expect(page.getByTestId('equity-chart')).toBeVisible()
  await page.getByRole('link', { name: 'Positions & orders' }).click()
  await expect(page).toHaveURL(/#\/trading/)
  await page.getByRole('tab', { name: 'Orders' }).click()
  await expect(page.getByText('insufficient buying power')).toBeVisible()
})

test('scanner page draws the price chart', async ({ page }) => {
  await page.goto('/#/scanner')
  await expect(page.getByTestId('symbol-chart')).toBeVisible()
  await expect(page.locator('[data-testid=symbol-chart] canvas').first()).toBeVisible()
})

test('controls need a token and report API errors', async ({ page }) => {
  await page.goto('/#/controls')
  const pause = page.getByRole('button', { name: 'Pause entries' })
  await expect(pause).toBeDisabled()
  await page.getByLabel('API token').fill('wrong')
  await pause.click()
  await expect(page.getByText('invalid or missing API token')).toBeVisible()
})

test('backtesting page shows runs, metrics, curve and trades', async ({ page }) => {
  await page.goto('/#/backtest')
  await expect(page.getByRole('heading', { name: 'November, default params' })).toBeVisible()
  await expect(page.getByTestId('backtest-detail').getByTestId('equity-chart')).toBeVisible()
  await expect(page.getByText('Profit factor')).toBeVisible()
  const run = page.getByRole('button', { name: 'Run backtest' })
  await expect(run).toBeDisabled()
  await page.getByLabel('API token').fill('wrong')
  await run.click()
  await expect(page.getByText('invalid or missing API token')).toBeVisible()
})
