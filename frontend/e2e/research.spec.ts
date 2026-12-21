import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'

test.beforeEach(async ({ page }) => mockApi(page))

test('daily strategy page compares the rules and shows the paper run', async ({ page }) => {
  await page.goto('/#/daily')
  await expect(page.getByTestId('daily-summary')).toContainText('Hold SPY')
  await expect(page.getByRole('row', { name: /after real-time data/ })).toBeVisible()
  await expect(page.getByTestId('daily-paper')).toContainText('Running')
  await expect(page.locator('[data-testid=compare-chart] canvas').first()).toBeVisible()
})

test('company stock page lists vests and opens the add form', async ({ page }) => {
  await page.goto('/#/rsu')
  await expect(page.getByTestId('rsu-lots')).toContainText('Long-term from Feb 3, 2027')
  await expect(page.getByTestId('rsu-upcoming')).toContainText('Feb 1, 2027')
  await page.getByRole('button', { name: 'Add vest' }).click()
  await expect(page.getByRole('dialog').getByLabel('Vest date')).toBeVisible()
})

test('company stock page fits a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  for (const path of ['/#/rsu', '/#/daily']) {
    await page.goto(path)
    await expect(page.getByTestId(path === '/#/rsu' ? 'rsu-lots' : 'daily-summary')).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  }
})

test('reports page has the monthly report', async ({ page }) => {
  await page.goto('/#/reports')
  await page.getByRole('tab', { name: 'Monthly' }).click()
  await expect(page.getByTestId('monthly-reports')).toContainText('November 2026 report')
  if (process.env.SCREENS) await page.screenshot({ path: `${process.env.SCREENS}/monthly.png` })
})
