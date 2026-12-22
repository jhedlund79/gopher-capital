import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { PortfoliosPage } from '@/pages/PortfoliosPage'
import type { PaperPortfolio, PortfoliosView } from '@/types/invest'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const portfolio = (over: Partial<PaperPortfolio> = {}): PaperPortfolio => ({
  id: 3, name: 'Steady', created_at: '2026-12-01T15:00:00Z', capital_cents: 1_000_000, cash_cents: 200_000,
  positions: [{ symbol: 'KO', since: '2026-12-01', paid_cents: 800_000, value_cents: 840_000, price: 70 }],
  orders: [], targets: [{ symbol: 'KO', weight_bps: 8000 }], rebalance: 'yearly', last_date: '2026-12-18',
  points: [{ date: '2026-12-17', value_cents: 1_000_000, benchmark_cents: 999_000 }, { date: '2026-12-18', value_cents: 1_040_000, benchmark_cents: 1_010_000 }],
  trades: [], costs_cents: 800, stats: { value_cents: 1_040_000, return: 0.04, benchmark_return: 0.01, max_drawdown: 0.02, benchmark_max_drawdown: 0.03 }, ...over,
})
const view = (portfolios: PaperPortfolio[]): PortfoliosView => ({
  available: true, benchmark: 'SPY', cost_bps: 10, portfolios,
  mixes: [{ id: 'market', name: 'Whole market', horizon: 'long', description: 'Three funds.', rebalance: 'yearly', holdings: [{ symbol: 'VTI', weight_bps: 6000 }, { symbol: 'BND', weight_bps: 4000 }] }],
})

let calls: { url: string; init?: RequestInit }[]
let current: PortfoliosView
let fail: string
beforeEach(() => {
  calls = []
  fail = ''
  resetTokenCache()
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    if (url.includes('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ token: 'tok', configured: true })))
    if (init?.method && fail) return Promise.resolve(new Response(JSON.stringify({ error: fail }), { status: 400 }))
    return Promise.resolve(new Response(JSON.stringify(current)))
  }))
})
afterEach(() => vi.unstubAllGlobals())
const renderPage = () => render(<TooltipProvider><PortfoliosPage /></TooltipProvider>)
const sent = (path: string) => JSON.parse(String(calls.find((c) => c.url.endsWith(path) && c.init?.method === 'POST')?.init?.body ?? 'null'))
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

it('starts a portfolio of own picks', async () => {
  current = view([])
  renderPage()
  const start = await screen.findByRole('button', { name: 'Start portfolio' })
  await waitFor(() => expect(start).toBeEnabled())
  type('Name', 'Mine')
  type('Ticker 1', 'axp')
  type('Ticker 2', 'KO')
  fireEvent.click(screen.getByRole('button', { name: 'Split evenly' }))
  type('Share 2 in percent', '60')
  expect(screen.getByTestId('mix-total')).toHaveTextContent('110% invested')
  fireEvent.click(start)
  expect(await screen.findByText(/more than 100%/)).toBeInTheDocument()
  expect(sent('/portfolios')).toBeNull()
  type('Share 2 in percent', '25.5')
  expect(screen.getByTestId('mix-total')).toHaveTextContent('75.5% invested, 24.5% stays in cash')
  fireEvent.click(start)
  await waitFor(() => expect(sent('/portfolios')).toEqual({
    name: 'Mine', capital_cents: 1_000_000, rebalance: 'none', days: 0, holdings: [{ symbol: 'AXP', weight_bps: 5000 }, { symbol: 'KO', weight_bps: 2550 }],
  }))
})

it('compares portfolios and sells a holding', async () => {
  current = view([portfolio()])
  renderPage()
  expect(await screen.findByTestId('portfolio-list')).toHaveTextContent('Steady$10,400.00+4.0%+1.0%')
  const sell = screen.getByRole('button', { name: 'Sell KO' })
  await waitFor(() => expect(sell).toBeEnabled())
  fireEvent.click(sell)
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('Trading by hand switches that off')
  fireEvent.click(within(dialog).getByRole('button', { name: 'Sell all' }))
  fireEvent.click(within(dialog).getByRole('button', { name: 'Place sell' }))
  await waitFor(() => expect(sent('/portfolios/3/orders')).toEqual({ symbol: 'KO', side: 'sell', amount_cents: 0, all: true }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

it('buys now while the market is open', async () => {
  current = { ...view([portfolio({ orders: [{ id: 7, symbol: 'SPY', side: 'buy', amount_cents: 50_000, placed_at: '2026-12-21T23:00:00Z' }] })]), market_open: true }
  renderPage()
  const waiting = within(await screen.findByTestId('waiting-orders')).getByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(waiting).toBeEnabled())
  fireEvent.click(waiting)
  await waitFor(() => expect(calls.some((c) => c.url.endsWith('/portfolios/3/orders/now') && c.init?.method === 'POST')).toBe(true))
  fireEvent.click(screen.getByRole('button', { name: 'Buy' }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('right away at the current price')
  type('Ticker', 'arkk')
  type('Amount ($)', '100')
  fireEvent.click(within(dialog).getByRole('button', { name: 'Buy now' }))
  await waitFor(() => expect(sent('/portfolios/3/orders')).toEqual({ symbol: 'ARKK', side: 'buy', amount_cents: 10_000, all: false, now: true, request_id: expect.any(String) }))
})

it('keeps the buy form open when the ticker is unknown', async () => {
  current = view([portfolio()])
  fail = 'no recent prices for ZZZ. Check the ticker'
  renderPage()
  const buy = await screen.findByRole('button', { name: 'Buy' })
  await waitFor(() => expect(buy).toBeEnabled())
  fireEvent.click(buy)
  type('Ticker', 'zzz')
  type('Amount ($)', '1,500')
  fireEvent.click(screen.getByRole('button', { name: 'Place buy' }))
  expect(await screen.findByText(/no recent prices for ZZZ/i)).toBeInTheDocument()
  expect(sent('/portfolios/3/orders')).toEqual({ symbol: 'ZZZ', side: 'buy', amount_cents: 150_000, all: false })
})

it('fills in the stocks handed over by the recommendations', async () => {
  current = view([portfolio()])
  window.location.hash = '#/portfolios?buy=NVDA,GE,<x>'
  renderPage()
  expect(await screen.findByLabelText('Ticker 2')).toHaveValue('GE')
  expect(screen.getByLabelText('Share 1 in percent')).toHaveValue('50')
  expect(screen.queryByLabelText('Ticker 3')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Start portfolio' }))
  await waitFor(() => expect(sent('/portfolios')).toMatchObject({ holdings: [{ symbol: 'NVDA', weight_bps: 5000 }, { symbol: 'GE', weight_bps: 5000 }] }))
  await waitFor(() => expect(window.location.hash).toBe('#/portfolios'))
})
