import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'

test('strategy lab shows rule strategies, walk-forward results and the AI rationale', async ({ page }) => {
  await mockApi(page)
  await page.goto('/#/lab')
  await expect(page.getByRole('heading', { name: 'Strategy lab' })).toBeVisible()
  const detail = page.getByTestId('lab-detail')
  await expect(detail.getByText('Late-morning trend')).toBeVisible()
  await expect(detail.getByTestId('lab-rules')).toContainText('EMA(9) is above EMA(21)')
  await expect(detail.getByTestId('lab-rationale')).toContainText('opening auction')
  await expect(detail.getByTestId('equity-chart')).toBeVisible()
  await page.getByRole('cell', { name: /Gap and go/ }).click()
  await expect(page.getByTestId('lab-detail').getByText(/Failed: out-of-sample net P&L/)).toBeVisible()
  await expect(page.getByTestId('lab-detail').getByRole('button', { name: 'Activate' })).toHaveCount(0)
})
