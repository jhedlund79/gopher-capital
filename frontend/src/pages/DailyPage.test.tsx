import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { DailyPage } from '@/pages/DailyPage'
import type { DailyRuleResult, DailyView } from '@/types/daily'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const rule = { id: 'rotation', name: 'Strongest funds', description: 'Three strongest funds.', symbols: ['SPY'], slots: 3 }
const stats = (cagr: number) => ({ total_return: 1, cagr, max_drawdown: 0.207, volatility: 0.13, sharpe: 0.65 })
const result: DailyRuleResult = {
  ...rule, stats: stats(0.082), final_cents: 219_146, costs_cents: 11_490, trades: 119, wins: 46, in_market: 0.98,
  halves: [{ label: 'a', rule: 0.54, benchmark: 1.253 }, { label: 'b', rule: 0.42, benchmark: 0.66 }], years: [{ label: '2025', rule: 0.218, benchmark: 0.177 }],
  verdict: 'worse', verdict_text: 'Did worse than holding SPY.', curve: [], same_dates: 0.023,
}
const view = (over: Partial<DailyView> = {}): DailyView => ({
  available: true, rules: [rule], benchmark: 'SPY', status: { running: false }, paper: null,
  backtest: {
    from: '2017-01-04', to: '2026-12-18', ran_at: new Date().toISOString(), feed: 'sip', capital_cents: 100_000, cost_bps: 10, benchmark: 'SPY',
    benchmark_stats: stats(0.142), benchmark_final_cents: 374_491, benchmark_curve: [], rules: [result], monthly_data_cents: 9_900, caveats: ['Taxes are left out.'],
    intraday: { run_id: 'x', strategy_id: 'momentum', from: '2026-01-05', to: '2026-12-18', sessions: 242, trades: 507, capital_cents: 100_000, net_pnl_cents: -24_868, data_cost_cents: 113_000, return: -0.249, return_after_data: -1.379, benchmark: 0.079 },
  },
  ...over,
})

let calls: { url: string; init?: RequestInit }[]
let current: DailyView
beforeEach(() => {
  calls = []
  current = view()
  resetTokenCache()
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    return Promise.resolve(new Response(JSON.stringify(url.includes('/auth/local-token') ? { token: 'tok', configured: true } : current), { status: 200 }))
  }))
})
afterEach(() => {
  vi.unstubAllGlobals()
  window.location.hash = ''
})
const renderPage = () => render(<TooltipProvider><DailyPage /></TooltipProvider>)

it('shows a losing rule as losing, next to SPY and the current strategy', async () => {
  renderPage()
  const table = await screen.findByTestId('daily-summary')
  expect(table).toHaveTextContent('Strongest funds+8.2%−20.7%')
  expect(table).toHaveTextContent('Hold SPY+14.2%')
  expect(screen.getByTestId('rule-rotation')).toHaveTextContent('Did worse')
  expect(screen.getByRole('row', { name: /Current strategy, before data cost/ })).toHaveTextContent('−24.9%')
  expect(screen.getByRole('row', { name: /after real-time data/ })).toHaveTextContent('−137.9%')
  expect(screen.getByText('Taxes are left out.')).toBeInTheDocument()
})

it('starts a paper run with virtual money', async () => {
  window.location.hash = '#/daily?tab=paper'
  renderPage()
  const start = await screen.findByRole('button', { name: 'Start paper run' })
  await waitFor(() => expect(start).toBeEnabled())
  fireEvent.change(screen.getByLabelText('Virtual money ($)'), { target: { value: '50' } })
  expect(start).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Virtual money ($)'), { target: { value: '2500' } })
  fireEvent.click(start)
  await waitFor(() => expect(calls.some((c) => c.url.endsWith('/daily/paper/start'))).toBe(true))
  expect(JSON.parse(String(calls.find((c) => c.url.endsWith('/daily/paper/start'))?.init?.body))).toEqual({ rule: 'rotation', capital_cents: 250_000, replace: false })
})

it('asks before replacing a stopped run', async () => {
  window.location.hash = '#/daily?tab=paper'
  current = view({ paper: { rule: 'rotation', active: false, started_at: '', capital_cents: 100_000, cash_cents: 100_000, positions: [], points: [], trades: [], costs_cents: 0, missed: 0 } })
  renderPage()
  const start = await screen.findByRole('button', { name: 'Start a new one' })
  await waitFor(() => expect(start).toBeEnabled())
  fireEvent.click(start)
  const dialog = await screen.findByRole('dialog')
  expect(calls.some((c) => c.url.endsWith('/daily/paper/start'))).toBe(false)
  fireEvent.click(within(dialog).getByRole('button', { name: 'Replace it' }))
  await waitFor(() => expect(calls.some((c) => c.url.endsWith('/daily/paper/start') && String(c.init?.body).includes('"replace":true'))).toBe(true))
})
