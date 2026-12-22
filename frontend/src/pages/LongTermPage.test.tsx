import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { LongTermPage } from '@/pages/LongTermPage'
import type { LongtermCandidate, LongtermConfig, LongtermView } from '@/types/longterm'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const cfg: LongtermConfig = {
  universe: ['NVDA', 'AXP'], benchmark: 'SPY', top_n: 1, weights: { momentum: 0.45, trend: 0.2, volatility: 0.2, drawdown: 0.15 },
  require_uptrend: true, cost_bps: 10, news_weight: 0.5, news_veto: true, news_candidates: 20, news_days: 30, holdings: ['AXP'],
}
const cand = (symbol: string, rank: number, over: Partial<LongtermCandidate> = {}): LongtermCandidate => ({
  symbol, rank, score: 1.2, price_score: 1, news_adjustment: 0.2, eligible: true,
  factors: { momentum_12_1: 0.42, return_1m: 0.02, trend: 0.12, volatility: 0.3, max_drawdown: 0.15, close: 180 },
  z: { momentum: 1, trend: 1, volatility: 0, drawdown: 0 }, reasons: ['Up 42% over the past year'],
  news: { score: 0.4, red_flag: false, summary: 'Strong data-center demand.', headlines: ['NVDA beats estimates'] }, ...over,
})

const view = (over: Partial<LongtermView> = {}): LongtermView => ({
  available: true, ai_ready: true, config: cfg, status: { running: false },
  ranking: {
    as_of: '2026-12-18', generated_at: new Date().toISOString(), feed: 'sip', config: cfg, eligible: 2, news_used: true, news_checked: 2, news_errors: 0,
    benchmark_return_1y: 0.14, disclaimer: 'Research only',
    top: [cand('NVDA', 1)],
    holdings: [{ ...cand('AXP', 2, { score: 0.1 }), in_top: false, out_of: 2, standing: 'Ranks #2 of 2: lower half of the list.' }],
    all: [cand('NVDA', 1), cand('AXP', 2)],
  },
  backtest: {
    from: '2021-12-31', to: '2026-12-18', benchmark: 'SPY', top_n: 1, cost_bps: 10,
    strategy: { total_return: 1.2, cagr: 0.17, max_drawdown: 0.3, volatility: 0.25, sharpe: 0.9 },
    benchmark_stats: { total_return: 0.8, cagr: 0.12, max_drawdown: 0.25, volatility: 0.18, sharpe: 0.8 },
    periods_beat: 34, periods: 60, avg_turnover: 0.4,
    curve: [{ date: '2022-01-03', strategy: 10000, benchmark: 10000 }, { date: '2026-12-18', strategy: 22000, benchmark: 18000 }],
    rebalances: [], years: [{ year: 2025, strategy: 0.2, benchmark: 0.15 }], news_included: false, caveats: ['Survivorship bias: today\u2019s list.'],
  },
  ...over,
})

let calls: { url: string; init?: RequestInit }[]
let current: LongtermView
beforeEach(() => {
  calls = []
  current = view()
  resetTokenCache()
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    const body = url.includes('/auth/local-token') ? { token: 'tok', configured: true } : current
    return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }))
  }))
})
afterEach(() => vi.unstubAllGlobals())

const renderPage = () => render(<TooltipProvider><LongTermPage /></TooltipProvider>)

describe('LongTermPage', () => {
  it('shows the picks, the holding standing, the backtest and the disclaimer', async () => {
    renderPage()
    expect(await screen.findByTestId('pick-NVDA')).toBeInTheDocument()
    expect(screen.getByText(/Research only, not financial advice/)).toBeInTheDocument()
    expect(screen.getByTestId('holding-AXP')).toHaveTextContent('Ranks #2 of 2')
    fireEvent.click(screen.getByTestId('pick-NVDA'))
    expect(screen.getByText('“NVDA beats estimates”')).toBeInTheDocument()
    fireEvent.mouseDown(screen.getByRole('tab', { name: /Backtest/ }))
    expect(await screen.findByText('34 / 60')).toBeInTheDocument()
    expect(screen.getByText(/Survivorship bias/)).toBeInTheDocument()
    window.location.hash = ''
  })

  it('separates buy from watch, says why and hands the buys to the paper portfolios', async () => {
    const check = (state: 'for' | 'against', detail: string) => ({ name: 'news' as const, state, detail })
    current = view({
      recommendations: {
        as_of: '2026-12-18', stale: false, owned: ['AXP'], method: { name: 'method', state: 'for', detail: 'Past picks averaged +10.8%.' },
        items: [
          { symbol: 'NVDA', rank: 1, close: 180, action: 'buy', checks: [check('for', 'Strong demand.')] },
          { symbol: 'GE', rank: 3, close: 300, action: 'buy', checks: [check('for', 'Big order.')] },
          { symbol: 'WMT', rank: 2, close: 90, action: 'watch', checks: [check('against', 'Guidance cut.')] },
        ],
        track: { calls: 2, followed: 1, finished: 0, return: 0.05, benchmark: 0.02, beat: 1 },
        calls: [],
      },
    })
    renderPage()
    expect(await screen.findByTestId('rec-NVDA')).toHaveTextContent('Buy')
    expect(screen.getByTestId('rec-WMT')).toHaveTextContent('Guidance cut.')
    expect(screen.getByTestId('rec-WMT')).toHaveTextContent('Watch')
    expect(screen.getByText(/AXP also ranks at the top, but you already own it/)).toBeInTheDocument()
    expect(screen.getByTestId('rec-track')).toHaveTextContent('1 of 2 Buy calls have results')
    fireEvent.click(screen.getByRole('button', { name: /Paper trade all 2/ }))
    expect(window.location.hash).toBe('#/portfolios?buy=NVDA,GE')
    window.location.hash = ''
  })

  it('starts a refresh with the token and shows progress', async () => {
    renderPage()
    const btn = await screen.findByRole('button', { name: /Refresh ranking/ })
    current = view({ status: { running: true, kind: 'ranking', step: 'reading news with the local AI (1 of 2: NVDA)' } })
    await waitFor(() => expect(btn).toBeEnabled())
    fireEvent.click(btn)
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/longterm/refresh') && c.init?.method === 'POST')).toBe(true))
    const post = calls.find((c) => c.url.endsWith('/longterm/refresh'))
    expect((post?.init?.headers as Record<string, string>).Authorization).toBe('Bearer tok')
    expect(await screen.findByTestId('lt-status')).toHaveTextContent('reading news with the local AI')
  })
})
