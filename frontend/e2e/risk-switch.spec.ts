import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'

// Risk tolerance from the header, the Risk & controls card and the command palette.
// With SCREENS=dir it also captures the menu and the confirm popover.
const dir = process.env.SCREENS
test.use({ viewport: { width: 1440, height: 1000 } })
test.beforeEach(async ({ page }) => mockApi(page))

test('header switch confirms, applies and refreshes the active profile', async ({ page }) => {
  await page.goto('/#/controls')
  const sw = page.getByTestId('risk-switch')
  await expect(sw).toContainText('Balanced')
  await sw.click()
  if (dir) await page.screenshot({ path: `${dir}/risk-menu.png`, clip: { x: 900, y: 0, width: 540, height: 420 } })
  await page.getByTestId('risk-option-aggressive').click()
  const confirm = page.getByTestId('risk-confirm')
  await expect(confirm).toContainText('Switch to Aggressive?')
  await expect(confirm).toContainText('Max total exposure')
  await expect(confirm).toContainText('$900.00')
  if (dir) await page.screenshot({ path: `${dir}/risk-confirm.png`, clip: { x: 900, y: 0, width: 540, height: 620 } })
  await page.getByTestId('risk-confirm-apply').click()
  await expect(page.getByTestId('toaster')).toContainText('Risk tolerance: Aggressive')
  await expect(confirm).toBeHidden()
  await expect(sw).toContainText('Aggressive')
  // The card on the page follows without a reload.
  await expect(page.getByTestId('risk-tolerance-card').getByRole('radio', { name: /Aggressive/ })).toHaveAttribute('aria-checked', 'true')
})

test('cancel leaves the profile unchanged', async ({ page }) => {
  await page.goto('/')
  await page.getByTestId('risk-switch').click()
  await page.getByTestId('risk-option-conservative').click()
  await page.getByTestId('risk-confirm').getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByTestId('risk-confirm')).toBeHidden()
  await expect(page.getByTestId('risk-switch')).toContainText('Balanced')
})

test('limits card switches with a confirm step', async ({ page }) => {
  await page.goto('/#/controls')
  const card = page.getByTestId('risk-tolerance-card')
  await card.getByRole('radio', { name: /Conservative/ }).click()
  await expect(page.getByTestId('risk-confirm')).toContainText('Switch to Conservative?')
  if (dir) await card.screenshot({ path: `${dir}/risk-card.png` })
  await page.getByTestId('risk-confirm-apply').click()
  await expect(page.getByTestId('risk-switch')).toContainText('Conservative')
})

test('command palette offers the risk presets', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByTestId('mode-badge')).toBeVisible() // the app renders after the token handshake
  await page.keyboard.press('Control+k')
  await page.getByPlaceholder('Type a page, symbol or command…').fill('risk aggr')
  await page.getByRole('option', { name: /Risk: Aggressive/ }).click()
  await expect(page.getByTestId('risk-confirm')).toContainText('Switch to Aggressive?')
})

test('header fits without truncation at common widths', async ({ page }) => {
  for (const width of [390, 1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/#/trading')
    await expect(page.getByTestId('risk-switch')).toBeVisible()
    const header = page.locator('header')
    const overflow = await header.evaluate((h) => h.scrollWidth - h.clientWidth)
    expect(overflow, `header overflow at ${width}px`).toBeLessThanOrEqual(0)
    const badge = page.getByTestId('mode-badge')
    const clipped = await badge.evaluate((b) => b.scrollWidth > b.clientWidth)
    expect(clipped, `mode badge clipped at ${width}px`).toBe(false)
  }
})
