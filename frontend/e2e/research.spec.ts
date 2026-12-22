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

test('company stock page fits a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  for (const path of ['/#/rsu', '/#/daily', '/#/portfolios']) {
    await page.goto(path)
    await expect(page.getByTestId({ '/#/rsu': 'rsu-lots', '/#/daily': 'daily-summary', '/#/portfolios': 'portfolio-detail' }[path]!)).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  }
})

test('reports page has the monthly report', async ({ page }) => {
  await page.goto('/#/reports')
  await page.getByRole('tab', { name: 'Monthly' }).click()
  await expect(page.getByTestId('monthly-reports')).toContainText('November 2026 report')
  if (process.env.SCREENS) await page.screenshot({ path: `${process.env.SCREENS}/monthly.png` })
})
