import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'

// Smoke tests for risk profiles and comparisons; with SCREENS=dir they also
// capture review screenshots of the states the page screenshots miss.
const dir = process.env.SCREENS
test.use({ viewport: { width: 1440, height: 1000 } })
test.beforeEach(async ({ page }) => mockApi(page))

test('risk & controls previews a risk preset before applying', async ({ page }) => {
  await page.goto('/#/controls')
  const card = page.getByTestId('risk-tolerance-card')
  await expect(card.getByRole('radio', { name: /Balanced/ })).toHaveAttribute('aria-checked', 'true')
  await card.getByRole('radio', { name: /Aggressive/ }).click()
  const preview = page.getByTestId('risk-confirm')
  await expect(preview.getByText('Max total exposure')).toBeVisible()
  await expect(preview.getByText('$900.00')).toBeVisible()
  await expect(preview.getByRole('button', { name: 'Apply Aggressive' })).toBeEnabled()
  if (dir) await preview.screenshot({ path: `${dir}/profiles-aggressive.png` })
})

test('backtest page compares presets with walk-forward and AI checks', async ({ page }) => {
  await page.goto('/#/backtest')
  await page.getByRole('radio', { name: 'Compare' }).click()
  await expect(page.getByTestId('compare-options')).toBeVisible()
  await expect(page.getByText('Up to 20 replays · runs one at a time, cancellable')).toBeVisible()
  if (dir) await page.locator('form').screenshot({ path: `${dir}/compare-form.png` })
  await page.getByRole('tab', { name: /Comparisons/ }).click()
  await page.getByText('Presets, November').click()
  const detail = page.getByTestId('comparison-detail')
  await expect(detail.getByText('Picked in-sample')).toBeVisible()
  await expect(detail.getByText('No AI comparison for this period')).toBeVisible()
  await expect(detail.getByTestId('compare-chart').locator('canvas').first()).toBeVisible()
  if (dir) {
    await page.waitForTimeout(600)
    await detail.screenshot({ path: `${dir}/comparison-walkforward.png` })
  }
  await page.getByText('AI gate, December').click()
  await expect(page.getByTestId('ai-compare').getByText('38 stored reviews')).toBeVisible()
  if (dir) {
    await page.waitForTimeout(600)
    await page.getByTestId('comparison-detail').screenshot({ path: `${dir}/comparison-ai.png` })
  }
})

test('limits have the trade-protection rules, off by default', async ({ page }) => {
  await page.goto('/#/controls?tab=limits')
  const rising = page.getByRole('switch', { name: 'Rising stop' })
  await expect(rising).not.toBeChecked()
  await expect(page.getByRole('switch', { name: 'Similar-stock limit' })).not.toBeChecked()
  await rising.click()
  await expect(rising).toBeChecked()
  if (dir) await page.locator('[data-slot=card]', { has: rising }).screenshot({ path: `${dir}/protection.png` })
})

test('a comparison over several held-out periods shows each one and the total', async ({ page }) => {
  await page.goto('/#/backtest')
  await page.getByRole('tab', { name: /Comparisons/ }).click()
  await page.getByText('Rising stop, autumn').click()
  const detail = page.getByTestId('comparison-detail')
  await expect(detail.getByTestId('walk-forward-rolling').getByText('Following the pick')).toBeVisible()
  await expect(detail.getByRole('columnheader', { name: /Period 3/ })).toBeVisible()
  await detail.getByRole('radio', { name: 'Period 1' }).click()
  await expect(detail.getByText('over held-out period 1')).toBeVisible()
  if (dir) {
    await page.waitForTimeout(600)
    await detail.screenshot({ path: `${dir}/comparison-rolling.png` })
  }
})
