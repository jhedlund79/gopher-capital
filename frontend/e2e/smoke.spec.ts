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

test('controls are authorized automatically and report API errors', async ({ page }) => {
  await page.goto('/#/controls')
  await expect(page.getByLabel('API token')).toHaveCount(0)
  const pause = page.getByRole('button', { name: 'Pause entries' })
  await expect(pause).toBeEnabled()
  await pause.click()
  await expect(page.getByText('invalid or missing API token')).toBeVisible()
})

test('falls back to a token box when automatic sign-in is unavailable', async ({ page }) => {
  await page.unrouteAll()
  await mockApi(page, { autoToken: false })
  await page.goto('/#/controls')
  const pause = page.getByRole('button', { name: 'Pause entries' })
  await expect(pause).toBeDisabled()
  await page.getByLabel('API token').fill('typed')
  await expect(pause).toBeEnabled()
})

test('the token box is on the opening tab, next to the buttons that need it', async ({ page }) => {
  await page.unrouteAll()
  await mockApi(page, { autoToken: false })
  for (const [path, button] of [['/#/longterm', 'Refresh ranking'], ['/#/autopilot', 'Run now']]) {
    await page.goto(path)
    await expect(page.getByRole('button', { name: button })).toBeVisible()
    await expect(page.getByLabel('API token')).toBeVisible()
    await expect(page.getByLabel('API token')).toHaveCount(1)
  }
})

test('alert settings in the bell menu opens the Alerts tab', async ({ page }) => {
  await page.goto('/')
  await page.getByRole('button', { name: /alerts/i }).click()
  await page.getByRole('link', { name: 'Alert settings' }).click()
  await expect(page.getByRole('tab', { name: 'Alerts' })).toHaveAttribute('aria-selected', 'true')
})

test('real money says so when the arming checklist cannot be loaded', async ({ page }) => {
  await page.route('**/api/v1/settings', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"database is locked"}' }))
  await page.goto('/#/real-money')
  await expect(page.getByText('What is still needed to arm could not be loaded')).toBeVisible()
  await expect(page.getByTestId('live-trading')).toBeVisible()
})

test('backtesting page shows runs, metrics, curve and trades', async ({ page }) => {
  await page.goto('/#/backtest')
  await expect(page.getByRole('heading', { name: 'November, momentum + ORB' })).toBeVisible()
  await expect(page.getByRole('group', { name: 'Strategies' }).getByRole('button', { name: /Opening-range breakout/ })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByTestId('backtest-detail').getByRole('table', { name: 'Results by strategy' })).toBeVisible()
  await expect(page.getByTestId('backtest-detail').getByTestId('equity-chart')).toBeVisible()
  await expect(page.getByText('Profit factor')).toBeVisible()
  const run = page.getByRole('button', { name: 'Run backtest' })
  await expect(run).toBeEnabled()
  await run.click()
  await expect(page.getByText('invalid or missing API token')).toBeVisible()
})

test('theme toggle switches light and dark and is remembered', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/')
  const html = page.locator('html')
  await expect(html).toHaveClass(/dark/)
  await page.getByRole('button', { name: 'Color theme' }).click()
  await page.getByRole('menuitemradio', { name: 'Light theme' }).click()
  await expect(html).not.toHaveClass(/dark/)
  await page.reload()
  await expect(html).not.toHaveClass(/dark/)
  await page.getByRole('button', { name: 'Color theme' }).click()
  await page.getByRole('menuitemradio', { name: 'Match system theme' }).click()
  await expect(html).toHaveClass(/dark/)
})

test('no page or tab is wider than a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const paths = [
    '/', '/trading', '/trading?tab=orders', '/trading?tab=fills', '/journal', '/performance', '/performance?tab=run', '/scanner', '/portfolios', '/monthly-investing',
    '/longterm?tab=portfolio', '/longterm?tab=backtest', '/longterm?tab=settings', '/daily?tab=paper', '/ai', '/ai?tab=models', '/lab',
    '/backtest', '/autopilot', '/autopilot?tab=guardrails', '/reports', '/reports?tab=daily', '/activity', '/controls',
    '/controls?tab=limits', '/controls?tab=filters', '/controls?tab=safeguards', '/controls?tab=costs', '/real-money',
    '/settings', '/settings?tab=strategies', '/settings?tab=ai', '/settings?tab=alerts', '/settings?tab=system',
  ]
  for (const path of paths) {
    await page.goto(`/#${path}`)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await expect(page.locator('main [data-slot=skeleton]')).toHaveCount(0)
    expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(390)
  }
})

test('settings this browser saved under the old app name carry over', async ({ page }) => {
  await page.goto('/')
  await page.evaluate(() => {
    localStorage.clear()
    localStorage.setItem('microtrader.theme', 'dark')
    localStorage.setItem('microtrader.setupDismissed', '1')
  })
  await page.reload()
  await expect(page.locator('html')).toHaveClass(/dark/)
  expect(await page.evaluate(() => ({ ...localStorage }))).toMatchObject({ 'gopher-capital.theme': 'dark', 'gopher-capital.setupDismissed': '1' })
  expect(await page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('microtrader')))).toEqual([])
})

test('the browser tab shows the gopher icon', async ({ page, request }) => {
  await page.goto('/')
  const hrefs = await page.locator('link[rel=icon]').evaluateAll((els) => els.map((e) => e.getAttribute('href')!))
  expect(hrefs).toEqual(['/favicon.ico', '/icons/gopher-favicon-32.png', '/icons/gopher-face-96.png'])
  for (const href of hrefs) {
    const res = await request.get(href)
    expect(res.ok(), href).toBe(true)
    expect(res.headers()['content-type'], href).toMatch(/^image\//)
  }
})
