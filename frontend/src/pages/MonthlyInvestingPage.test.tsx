import '@testing-library/jest-dom/vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { MonthlyInvestingPage } from '@/pages/MonthlyInvestingPage'
import type { MonthlyPlanView, MonthlyView } from '@/types/autoinvest'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const plan: MonthlyPlanView = {
  id: 1, name: 'S&P 500', holdings: [{ symbol: 'SPY', weight_bps: 10_000 }], amount_cents: 10_000, day: 1, on: true, value_cents: 10_200, cost_cents: 10_000, test: null,
  next_date: '2027-01-04', next_parts: [{ symbol: 'SPY', amount_cents: 10_000, spent_cents: 0 }], month_bought: false,
}
const bonds: MonthlyPlanView = { ...plan, id: 2, name: 'Bonds', holdings: [{ symbol: 'BND', weight_bps: 10_000 }], value_cents: 0, cost_cents: 0, next_parts: [{ symbol: 'BND', amount_cents: 10_000, spent_cents: 0 }] }
const phrase = 'ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00'
const view = (over: Partial<MonthlyView> = {}): MonthlyView => ({
  mode: 'paper', dry_run: false, connected: true, cash_cents: 50_000, plans: [plan], limit_cents: 100_000, monthly_cents: 10_000, lock: { armed: false }, can_arm: false, requirements: [],
  problems: [], halted: false, market_open: true, benchmark: 'SPY',
  totals: { value_cents: 10_200, cost_cents: 10_000, gain_cents: 200, return: 0.02, benchmark_cents: 10_100, benchmark_return: 0.01, realized_cents: 0 },
  holdings: [{ plan: 1, symbol: 'SPY', qty: 0.1379, cost_cents: 10_000, value_cents: 10_200 }], purchases: [], orders: [], points: [], dry_runs: [],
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

const row = async (name: string) => within((await screen.findByRole('heading', { name })).closest('[data-testid=monthly-plan-row]') as HTMLElement)

it('saves a first plan before any account is connected', async () => {
  current = view({ mode: 'off', connected: false, plans: [], limit_cents: 0, monthly_cents: 0, holdings: [] })
  renderPage()
  const save = await screen.findByRole('button', { name: 'Save plan' })
  await waitFor(() => expect(save).toBeEnabled())
  expect(screen.getByTestId('monthly-mode')).toHaveTextContent('NOT CONNECTED')
  expect(screen.getByLabelText('Ticker 1')).toHaveValue('SPY')
  expect(screen.getByLabelText('Plan name')).toHaveValue('S&P 500')
  type('Every month ($)', '200')
  type('Total limit ($)', '100')
  fireEvent.click(save)
  expect(await screen.findByText(/at least the monthly amount/)).toBeInTheDocument()
  expect(sent('/autoinvest/plan', 'PUT')).toBeNull()
  type('Total limit ($)', '2,400')
  fireEvent.click(save)
  await waitFor(() => expect(sent('/autoinvest/plan', 'PUT')).toEqual({ id: 0, name: 'S&P 500', holdings: [{ symbol: 'SPY', weight_bps: 10_000 }], amount_cents: 20_000, limit_cents: 240_000, day: 1, on: true }))
})

it('adds a second plan and leaves the first one alone', async () => {
  current = view()
  renderPage()
  const add = await screen.findByRole('button', { name: 'Add plan' })
  expect(screen.queryByTestId('monthly-plan')).not.toBeInTheDocument()
  fireEvent.click(add)
  expect(screen.getByLabelText('Plan name')).toHaveValue('S&P 500 2') // the name is taken
  type('Ticker 1', 'BND')
  expect(screen.getByLabelText('Plan name')).toHaveValue('My own mix')
  type('Plan name', 'Bonds')
  type('Every month ($)', '950')
  expect(screen.getByText(/together buy for \$1,?050.00 a month/)).toBeInTheDocument()
  type('Every month ($)', '100')
  const save = screen.getByRole('button', { name: 'Save plan' })
  await waitFor(() => expect(save).toBeEnabled())
  current = view({ plans: [plan, bonds], monthly_cents: 20_000 })
  fireEvent.click(save)
  expect(await screen.findByText('Saved: Bonds, $100.00 a month in BND.')).toBeInTheDocument()
  expect(sent('/autoinvest/plan', 'PUT')).toEqual({ id: 0, name: 'Bonds', holdings: bonds.holdings, amount_cents: 10_000, limit_cents: 100_000, day: 1, on: true })
  expect(screen.queryByTestId('monthly-plan')).not.toBeInTheDocument()
  expect(screen.getAllByTestId('monthly-plan-row')).toHaveLength(2)
})

it('buys the plan whose button was pressed, and removes only one that holds nothing', async () => {
  current = view({ plans: [plan, bonds], monthly_cents: 20_000 })
  renderPage()
  const second = await row('Bonds')
  const buy = second.getByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(buy).toBeEnabled())
  fireEvent.click(buy)
  expect(sent('/autoinvest/buy')).toBeNull()
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('Buy Bonds now?')
  expect(within(dialog).getByTestId('monthly-buy-list')).toHaveTextContent('BNDabout $100.00')
  fireEvent.click(within(dialog).getByRole('button', { name: 'Buy now' }))
  await waitFor(() => expect(sent('/autoinvest/buy')).toEqual({ id: 2, holdings: bonds.holdings, amount_cents: 10_000 }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect((await row('S&P 500')).queryByRole('button', { name: 'Remove' })).not.toBeInTheDocument()
  fireEvent.click((await row('Bonds')).getByRole('button', { name: 'Remove' }))
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove plan' }))
  await waitFor(() => expect(calls.some((c) => c.url.endsWith('/autoinvest/plan/2') && c.init?.method === 'DELETE')).toBe(true))
})

it('sells what one plan holds, after a confirmation', async () => {
  current = view({ plans: [plan, { ...bonds, name: 'More SPY' }], holdings: [{ plan: 1, symbol: 'SPY', qty: 0.1, cost_cents: 10_000, value_cents: 10_200 }, { plan: 2, symbol: 'SPY', qty: 0.2, cost_cents: 20_000, value_cents: 20_400 }] })
  renderPage()
  const line = within((await screen.findByRole('cell', { name: 'More SPY' })).closest('tr') as HTMLElement)
  await waitFor(() => expect(line.getByRole('button', { name: 'Sell' })).toBeEnabled())
  fireEvent.click(line.getByRole('button', { name: 'Sell' }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('Sells everything More SPY holds of SPY')
  expect(dialog).toHaveTextContent('virtual money')
  fail = 'the market is closed'
  fireEvent.click(within(dialog).getByRole('button', { name: 'Sell SPY' }))
  expect(await within(dialog).findByText(/market is closed/)).toBeInTheDocument()
  expect(sent('/autoinvest/sell')).toEqual({ plan: 2, symbol: 'SPY' })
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
  expect(within(dialog).getByTestId('monthly-arm-list')).toHaveTextContent('S&P 500: $100.00 a month in SPY')
  type(`Type: ${phrase}`, 'arm monthly investing')
  fireEvent.click(within(dialog).getByRole('button', { name: 'Arm with real money' }))
  expect(await within(dialog).findByText(/exactly as shown/)).toBeInTheDocument()
  expect(sent('/autoinvest/arm')).toBeNull()
  type(`Type: ${phrase}`, phrase)
  fireEvent.click(within(dialog).getByRole('button', { name: 'Arm with real money' }))
  await waitFor(() => expect(sent('/autoinvest/arm')).toEqual({ phrase, plans: [{ id: 1, holdings: plan.holdings, amount_cents: 10_000 }] }))
})

it('disarms, and warns that a higher amount does too', async () => {
  current = view({ mode: 'live', lock: { armed: true, armed_at: '2026-12-01T15:00:00Z' } })
  renderPage()
  const off = await screen.findByRole('button', { name: 'Disarm' })
  await waitFor(() => expect(off).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
  expect(screen.queryByText(/disarms\. You arm again/)).not.toBeInTheDocument()
  type('Every month ($)', '50')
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
  expect(await screen.findByRole('dialog')).toHaveTextContent('this month counts as bought for every plan')
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Use it' }))
  await waitFor(() => expect(sent('/autoinvest/accept')).toEqual({}))
})

// Reported on 2026-12-23: the form showed the S&P 500, unsaved, while an older
// mix was saved, and Buy now bought that one.
it('does not buy while the form differs from the saved plan', async () => {
  const older = { ...plan, holdings: [{ symbol: 'VTI', weight_bps: 6000 }, { symbol: 'VXUS', weight_bps: 4000 }] }
  current = view({ plans: [{ ...older, next_parts: [{ symbol: 'VTI', amount_cents: 6_000, spent_cents: 0 }, { symbol: 'VXUS', amount_cents: 4_000, spent_cents: 0 }] }] })
  renderPage()
  const buy = await screen.findByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(buy).toBeEnabled())
  expect(screen.getByTestId('monthly-plan-row')).toHaveTextContent('$100.00 a month in 60% VTI, 40% VXUS, on day 1')
  fireEvent.click(buy)
  expect(await screen.findByTestId('monthly-buy-list')).toHaveTextContent('VTIabout $60.00VXUSabout $40.00')
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

  fireEvent.click(screen.getByRole('button', { name: 'Edit' }))
  expect(buy).toBeEnabled()
  type('Ticker 1', 'SPY')
  expect(buy).toBeDisabled()
  expect(screen.getByTestId('monthly-plan-row')).toHaveTextContent('not saved')
  expect(screen.getByText(/The saved plan is still \$100.00 a month in 60% VTI, 40% VXUS/)).toBeInTheDocument()
  fail = 'the shares must add up'
  fireEvent.click(screen.getByRole('button', { name: 'Save plan' }))
  expect(await screen.findByText(/Not saved: .*add up/)).toBeInTheDocument()
  expect(buy).toBeDisabled()

  fail = ''
  current = view()
  fireEvent.click(screen.getByRole('button', { name: 'Save plan' }))
  expect(await screen.findByText(/^Saved: S&P 500, /)).toBeInTheDocument()
  await waitFor(() => expect(buy).toBeEnabled())
})

it('shows what was not bought, and does not offer a second purchase', async () => {
  current = view({ plans: [{ ...plan, month_bought: true }], purchases: [{ plan: 1, plan_name: 'S&P 500', period: '2026-12', started_at: '2026-12-23T18:05:00Z', amount_cents: 10_000, spent_cents: 6_000, done: false,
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
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
  const save = screen.getByRole('button', { name: 'Save plan' })
  await waitFor(() => expect(save).toBeEnabled())
  type('Ticker 1', 'VTI')
  down = true
  current = view({ plans: [{ ...plan, holdings: [{ symbol: 'VTI', weight_bps: 10_000 }] }] })
  fireEvent.click(save)
  expect(await screen.findByText('Could not refresh')).toBeInTheDocument()
  expect(screen.getByText('Saved: S&P 500, $100.00 a month in VTI.')).toBeInTheDocument()
  expect(screen.getByTestId('monthly-plan-row')).toHaveTextContent('$100.00 a month in VTI, on day 1')
})

// The same review: hours later a failed refresh went back to that answer.
it('forgets the answer to a change once a refresh came through', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  try {
    current = view()
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
    const save = screen.getByRole('button', { name: 'Save plan' })
    await waitFor(() => expect(save).toBeEnabled())
    fireEvent.click(save)
    await screen.findByText(/^Saved: /)
    current = view({ plans: [{ ...plan, name: 'Renamed elsewhere' }] })
    await act(() => vi.advanceTimersByTimeAsync(16_000))
    expect(await screen.findByRole('heading', { name: 'Renamed elsewhere' })).toBeInTheDocument()
    down = true
    await act(() => vi.advanceTimersByTimeAsync(16_000))
    expect(await screen.findByText('Could not refresh')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Renamed elsewhere' })).toBeInTheDocument()
  } finally {
    vi.useRealTimers()
  }
})

it('says that the total limit is reached instead of naming a next purchase', async () => {
  current = view({ limit_cents: 15_000 })
  const { unmount } = renderPage()
  const line = await screen.findByTestId('monthly-plan-row')
  expect(line).toHaveTextContent('Nothing more is bought: $100.00 is invested, and another $100.00 would pass your total limit of $150.00.')
  expect(line).not.toHaveTextContent('Next purchase')
  unmount()
  current = view({ limit_cents: 20_000 }) // it just fits
  renderPage()
  expect(await screen.findByTestId('monthly-plan-row')).toHaveTextContent('Next purchase')
})
