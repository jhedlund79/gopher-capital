import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { MonthlyInvestingPage } from '@/pages/MonthlyInvestingPage'
import type { MonthlyView } from '@/types/autoinvest'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const plan = { holdings: [{ symbol: 'SPY', weight_bps: 10_000 }], amount_cents: 10_000, limit_cents: 100_000, day: 1, on: true }
const phrase = 'ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00'
const view = (over: Partial<MonthlyView> = {}): MonthlyView => ({
  mode: 'paper', dry_run: false, connected: true, cash_cents: 50_000, plan, lock: { armed: false }, can_arm: false, requirements: [], test: null,
  next_date: '2027-01-04', next_parts: [{ symbol: 'SPY', amount_cents: 10_000, spent_cents: 0 }], month_bought: false, problems: [], halted: false, market_open: true, benchmark: 'SPY',
  totals: { value_cents: 10_200, cost_cents: 10_000, gain_cents: 200, return: 0.02, benchmark_cents: 10_100, benchmark_return: 0.01, realized_cents: 0 },
  holdings: [{ symbol: 'SPY', qty: 0.1379, cost_cents: 10_000, value_cents: 10_200 }], purchases: [], orders: [], points: [], dry_runs: [],
  mixes: [{ id: 'sp500', name: 'S&P 500', horizon: 'long', description: 'One fund.', rebalance: 'none', holdings: [{ symbol: 'SPY', weight_bps: 10_000 }] }], ...over,
})

let calls: { url: string; init?: RequestInit }[]
let current: MonthlyView
let fail: string
let down: boolean // reading fails, changes work
beforeEach(() => {
  calls = []
  fail = ''
  down = false
  resetTokenCache()
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    if (url.includes('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ token: 'tok', configured: true })))
    if (init?.method && fail) return Promise.resolve(new Response(JSON.stringify({ error: fail }), { status: 409 }))
    if (!init?.method && down) return Promise.resolve(new Response(JSON.stringify({ error: 'down' }), { status: 500 }))
    return Promise.resolve(new Response(JSON.stringify(current)))
  }))
})
afterEach(() => vi.unstubAllGlobals())
const renderPage = () => render(<TooltipProvider><MonthlyInvestingPage /></TooltipProvider>)
const sent = (path: string, method = 'POST') => JSON.parse(String(calls.find((c) => c.url.endsWith(path) && c.init?.method === method)?.init?.body ?? 'null'))
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

it('saves a first plan before any account is connected', async () => {
  current = view({ mode: 'off', connected: false, plan: null, holdings: [], next_date: undefined })
  renderPage()
  const save = await screen.findByRole('button', { name: 'Save plan' })
  await waitFor(() => expect(save).toBeEnabled())
  expect(screen.getByTestId('monthly-mode')).toHaveTextContent('NOT CONNECTED')
  expect(screen.getByLabelText('Ticker 1')).toHaveValue('SPY')
  type('Every month ($)', '200')
  type('Total limit ($)', '100')
  fireEvent.click(save)
  expect(await screen.findByText(/at least the monthly amount/)).toBeInTheDocument()
  expect(sent('/autoinvest/plan', 'PUT')).toBeNull()
  type('Total limit ($)', '2,400')
  fireEvent.click(save)
  await waitFor(() => expect(sent('/autoinvest/plan', 'PUT')).toEqual({ holdings: [{ symbol: 'SPY', weight_bps: 10_000 }], amount_cents: 20_000, limit_cents: 240_000, day: 1, on: true }))
})

it('buys the month and sells a holding only after a confirmation', async () => {
  current = view()
  renderPage()
  expect(await screen.findByTestId('monthly-next')).toHaveTextContent('Next purchase')
  const buy = screen.getByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(buy).toBeEnabled())
  fireEvent.click(buy)
  expect(sent('/autoinvest/buy')).toBeNull()
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Buy now' }))
  await waitFor(() => expect(sent('/autoinvest/buy')).toEqual({ holdings: plan.holdings, amount_cents: 10_000 }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  fireEvent.click(screen.getByRole('button', { name: 'Sell' }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('virtual money')
  fail = 'the market is closed'
  fireEvent.click(within(dialog).getByRole('button', { name: 'Sell SPY' }))
  expect(await within(dialog).findByText(/market is closed/)).toBeInTheDocument()
  expect(sent('/autoinvest/sell')).toEqual({ symbol: 'SPY' })
})

it('arms only with the exact phrase and all requirements met', async () => {
  const req = { title: 'Alerts reach a phone (ntfy)', met: false, detail: 'Not set up.' }
  current = view({ mode: 'live', phrase, requirements: [req] })
  const { unmount } = renderPage()
  expect(await screen.findByTestId('monthly-requirements')).toHaveTextContent('Not set up.')
  expect(screen.getByTestId('monthly-mode')).toHaveTextContent('LOCKED')
  expect(screen.getByRole('button', { name: 'Arm with real money' })).toBeDisabled()
  unmount()

  current = view({ mode: 'live', phrase, can_arm: true, requirements: [{ ...req, met: true }] })
  renderPage()
  const arm = await screen.findByRole('button', { name: 'Arm with real money' })
  await waitFor(() => expect(arm).toBeEnabled())
  fireEvent.click(arm)
  const dialog = await screen.findByRole('dialog')
  type(`Type: ${phrase}`, 'arm monthly investing')
  fireEvent.click(within(dialog).getByRole('button', { name: 'Arm with real money' }))
  expect(await within(dialog).findByText(/exactly as shown/)).toBeInTheDocument()
  expect(sent('/autoinvest/arm')).toBeNull()
  type(`Type: ${phrase}`, phrase)
  fireEvent.click(within(dialog).getByRole('button', { name: 'Arm with real money' }))
  await waitFor(() => expect(sent('/autoinvest/arm')).toEqual({ phrase, holdings: plan.holdings }))
})

it('disarms, and warns that a higher amount does too', async () => {
  current = view({ mode: 'live', lock: { armed: true, armed_at: '2026-12-01T15:00:00Z' } })
  renderPage()
  const off = await screen.findByRole('button', { name: 'Disarm' })
  await waitFor(() => expect(off).toBeEnabled())
  expect(screen.queryByText(/disarms\. You arm again/)).not.toBeInTheDocument()
  type('Every month ($)', '150')
  expect(screen.getByText(/disarms\. You arm again/)).toBeInTheDocument()
  fireEvent.click(off)
  await waitFor(() => expect(sent('/autoinvest/disarm')).toEqual({}))
})

it('stops on a difference until the owner takes the account as it is', async () => {
  current = view({ halted: true, problems: ['SPY: the account holds 1, the app bought 0.1379'], blocked: 'the account does not match' })
  renderPage()
  const box = await screen.findByTestId('monthly-halted')
  expect(box).toHaveTextContent('the account holds 1')
  expect(screen.getByRole('button', { name: 'Buy now' })).toBeDisabled()
  const use = within(box).getByRole('button', { name: 'Use the account as it is' })
  await waitFor(() => expect(use).toBeEnabled())
  fireEvent.click(use)
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Use it' }))
  await waitFor(() => expect(sent('/autoinvest/accept')).toEqual({}))
})

// Reported on 2026-12-23: the form showed the S&P 500, unsaved, while an older
// mix was saved, and Buy now bought that one.
it('does not buy while the form differs from the saved plan', async () => {
  const older = { ...plan, holdings: [{ symbol: 'VTI', weight_bps: 6000 }, { symbol: 'VXUS', weight_bps: 4000 }] }
  current = view({ plan: older, next_parts: [{ symbol: 'VTI', amount_cents: 6_000, spent_cents: 0 }, { symbol: 'VXUS', amount_cents: 4_000, spent_cents: 0 }] })
  renderPage()
  const buy = await screen.findByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(buy).toBeEnabled())
  expect(screen.getByTestId('monthly-next')).toHaveTextContent('Saved plan: $100.00 a month in 60% VTI, 40% VXUS.')
  fireEvent.click(buy)
  expect(await screen.findByTestId('monthly-buy-list')).toHaveTextContent('VTIabout $60.00VXUSabout $40.00')
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

  type('Ticker 1', 'SPY')
  expect(buy).toBeDisabled()
  expect(screen.getByTestId('monthly-next')).toHaveTextContent('not saved')
  expect(screen.getByText(/The saved plan is still \$100.00 a month in 60% VTI, 40% VXUS/)).toBeInTheDocument()
  fail = 'the shares must add up'
  fireEvent.click(screen.getByRole('button', { name: 'Save plan' }))
  expect(await screen.findByText(/Not saved: .*add up/)).toBeInTheDocument()
  expect(buy).toBeDisabled()

  fail = ''
  current = view()
  fireEvent.click(screen.getByRole('button', { name: 'Save plan' }))
  expect(await screen.findByText('Saved: $100.00 a month in SPY.')).toBeInTheDocument()
  await waitFor(() => expect(buy).toBeEnabled())
})

it('shows what was not bought, and does not offer a second purchase', async () => {
  current = view({ month_bought: true, purchases: [{ period: '2026-12', started_at: '2026-12-23T18:05:00Z', amount_cents: 10_000, spent_cents: 6_000, done: false,
    parts: [{ symbol: 'VTI', amount_cents: 6_000, spent_cents: 6_000 }, { symbol: 'BND', amount_cents: 4_000, spent_cents: 0, note: 'waiting for a reliable price for BND' }] }] })
  renderPage()
  expect(await screen.findByTestId('monthly-purchases')).toHaveTextContent('VTI $60.00BND not bought yetBND: waiting for a reliable price')
  await waitFor(() => expect(screen.getByRole('button', { name: 'Sell' })).toBeEnabled())
  expect(screen.getByRole('button', { name: 'Buy now' })).toBeDisabled()
})

// Review of 2026-12-23: with the refresh after it failing, a saved plan was called unsaved.
it('shows the saved plan also when the page cannot reload after saving', async () => {
  current = view()
  renderPage()
  const save = await screen.findByRole('button', { name: 'Save plan' })
  await waitFor(() => expect(save).toBeEnabled())
  type('Ticker 1', 'VTI')
  down = true
  current = view({ plan: { ...plan, holdings: [{ symbol: 'VTI', weight_bps: 10_000 }] } })
  fireEvent.click(save)
  expect(await screen.findByText('Could not refresh')).toBeInTheDocument()
  expect(screen.getByText('Saved: $100.00 a month in VTI.')).toBeInTheDocument()
  expect(screen.queryByText(/Not saved yet/)).not.toBeInTheDocument()
  expect(screen.getByTestId('monthly-next')).toHaveTextContent('Saved plan: $100.00 a month in VTI.')
})

it('says that the total limit is reached instead of naming a next purchase', async () => {
  current = view({ month_bought: true, plan: { ...plan, limit_cents: 15_000 } })
  const { unmount } = renderPage()
  expect(await screen.findByTestId('monthly-next')).toHaveTextContent('Nothing more is bought: $100.00 is invested, and another $100.00 would pass your total limit of $150.00.')
  expect(screen.getByTestId('monthly-next')).not.toHaveTextContent('Next purchase')
  unmount()
  current = view({ plan: { ...plan, limit_cents: 20_000 } }) // it just fits
  renderPage()
  expect(await screen.findByTestId('monthly-next')).toHaveTextContent('Next purchase')
})
