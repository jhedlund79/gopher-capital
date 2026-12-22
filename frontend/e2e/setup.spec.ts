import { expect, test } from '@playwright/test'

import { mockApi } from './mockApi'
import { freshSetup } from './setupMocks'

// The first-run wizard opens by itself on a fresh install and stays
// reachable from Settings and the command palette after it is dismissed.
test.use({ viewport: { width: 1440, height: 1000 } })
const dir = process.env.SCREENS

test('wizard opens on a fresh install, can be dismissed and reopened', async ({ page }) => {
  await mockApi(page)
  await page.route('**/api/v1/setup/status', (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify(freshSetup()) }))
  await page.goto('/')
  const dialog = page.getByRole('dialog', { name: /Set up Gopher Capital/ })
  await expect(dialog).toBeVisible()
  await expect(dialog.getByText('2 of 8 done')).toBeVisible()
  // The first failing step shows its fix right away.
  await expect(dialog.getByText('ALPACA_SECRET_KEY=your-paper-secret')).toBeVisible()
  await expect(dialog).not.toContainText('test-token')
  if (dir) await page.screenshot({ path: `${dir}/setup-wizard.png` })
  await dialog.getByTestId('setup-step-ollama').getByRole('button', { name: 'How to fix' }).click()
  await expect(dialog.getByText('brew install ollama')).toBeVisible()
  if (dir) await page.screenshot({ path: `${dir}/setup-wizard-ollama.png` })

  await dialog.getByLabel("Don't open this automatically").check()
  await dialog.getByRole('button', { name: 'Later' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByTestId('setup-launcher')).toBeVisible()

  await page.reload()
  await expect(page.getByTestId('setup-launcher')).toBeVisible()
  await expect(page.getByRole('dialog')).toBeHidden()

  await page.goto('/#/settings?tab=system')
  await page.getByRole('button', { name: 'Open setup checklist' }).click()
  await expect(page.getByRole('dialog', { name: /Set up Gopher Capital/ })).toBeVisible()
  await page.keyboard.press('Escape')

  await page.keyboard.press('Control+k')
  await page.getByPlaceholder('Type a page, symbol or command…').fill('setup')
  await page.getByRole('option', { name: 'Open setup checklist' }).click()
  await expect(page.getByRole('dialog', { name: /Set up Gopher Capital/ })).toBeVisible()
})

test('no wizard when everything is set up', async ({ page }) => {
  await mockApi(page)
  await page.goto('/')
  await expect(page.getByText('Account').first()).toBeVisible()
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(page.getByTestId('setup-launcher')).toBeHidden()
})
