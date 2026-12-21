import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { BacktestMetrics, Comparison, ComparisonSegment, ProfilesView, RiskProfile } from '@/types/api'

import { ComparisonDetail } from './BacktestCompare'
import { RiskProfilesCard } from './RiskProfiles'

vi.mock('lightweight-charts', () => {
  const series = { setData: vi.fn(), applyOptions: vi.fn(), createPriceLine: vi.fn() }
  const chart = { addSeries: vi.fn(() => series), timeScale: vi.fn(() => ({ fitContent: vi.fn() })), remove: vi.fn() }
  return { createChart: vi.fn(() => chart), LineSeries: {}, LineStyle: { Solid: 0, Dotted: 1, Dashed: 2, LargeDashed: 3, SparseDotted: 4 },
    ColorType: { Solid: 'solid' }, TickMarkType: {} }
})

afterEach(() => vi.unstubAllGlobals())

const risk = (exp: number, per: number, pos: number) => ({ max_open_positions: pos, max_exposure_cents: exp, max_position_value_cents: exp / 2,
  risk_per_trade_min_cents: 300, risk_per_trade_max_cents: per, daily_loss_limit_cents: 1000, max_trades_per_day: 3 })

const profile = (id: string, name: string, r: ReturnType<typeof risk>, preview: RiskProfile['preview']): RiskProfile => ({
  id, name, summary: `${name} summary`, highlights: [`${name} highlight`], risk: r, params: {}, param_changes: {}, preview, available: true,
})

const view = (match: string): ProfilesView => ({
  match: { profile: match, risk: match === 'custom' ? 'balanced' : match, params: match },
  profiles: [
    profile('conservative', 'Conservative', risk(25000, 250, 1), [
      { section: 'risk', key: 'max_exposure_cents', from: 50000, to: 25000, money: true },
      { section: 'strategy', key: 'relvol_min', from: 1.5, to: 2 },
      { section: 'strategy', key: 'momentum_min', from: 0.002, to: 0.003 },
    ]),
    profile('balanced', 'Balanced', risk(50000, 500, 2), match === 'balanced' ? [] : [{ section: 'strategy', key: 'rsi_min', from: 52, to: 50 }]),
    profile('aggressive', 'Aggressive', risk(90000, 500, 3), [{ section: 'risk', key: 'max_open_positions', from: 2, to: 3 }]),
  ],
})

function stubApi(routes: Record<string, unknown>, calls: { url: string; init?: RequestInit }[] = []) {
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    if (url.includes('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ token: 'tok', configured: true })))
    const key = Object.keys(routes).find((k) => url.includes(k))
    return Promise.resolve(new Response(JSON.stringify(key ? routes[key] : {}), { status: key ? 200 : 404 }))
  }))
  return calls
}

describe('RiskProfilesCard', () => {
  it('shows the active preset and previews exactly what changes before applying', async () => {
    const calls = stubApi({ '/profiles/conservative/apply': view('conservative'), '/profiles': view('balanced') })
    const onApplied = vi.fn()
    render(<RiskProfilesCard token={{ kind: 'auto', token: 'tok' }} version={0} onApplied={onApplied} />)
    expect(await screen.findByText('Active: Balanced')).toBeInTheDocument()
    // Balanced is picked and already in effect: nothing to apply.
    expect(await screen.findByText('Nothing: this preset is already in effect.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Apply Balanced/ })).toBeDisabled()

    fireEvent.click(screen.getByRole('radio', { name: /Conservative/ }))
    const preview = screen.getByTestId('profile-preview')
    expect(within(preview).getByText('3 values change')).toBeInTheDocument()
    expect(within(preview).getByText('Max total exposure')).toBeInTheDocument()
    expect(within(preview).getByText('$500.00')).toBeInTheDocument()
    expect(within(preview).getByText('$250.00')).toBeInTheDocument()
    expect(within(preview).getByText('0.30%')).toBeInTheDocument() // momentum_min as a percentage
    fireEvent.click(screen.getByRole('button', { name: /Apply Conservative/ }))
    await waitFor(() => expect(onApplied).toHaveBeenCalled())
    const post = calls.find((c) => c.init?.method === 'POST')
    expect(post?.url).toBe('/api/v1/profiles/conservative/apply')
    expect((post?.init?.headers as Record<string, string>).Authorization).toBe('Bearer tok')
    expect(await screen.findByText(/Conservative applied/)).toBeInTheDocument()
  })

  it('says Custom when values were edited by hand', async () => {
    stubApi({ '/profiles': view('custom') })
    render(<RiskProfilesCard token={{ kind: 'auto', token: 'tok' }} version={0} onApplied={() => undefined} />)
    expect(await screen.findByTestId('profile-active')).toHaveTextContent('Custom')
    expect(screen.getByText(/risk limits match Balanced; strategy parameters are custom/)).toBeInTheDocument()
  })
})

const metrics = (net: number, trades: number): BacktestMetrics => ({
  starting_capital_cents: 100000, final_equity_cents: 100000 + net, net_pnl_cents: net, return_pct: net / 1000, trades, wins: trades ? 1 : 0,
  losses: trades > 1 ? trades - 1 : 0, win_rate: trades ? 1 / trades : 0, avg_win_cents: 0, avg_loss_cents: 0, profit_factor: 1.2, expectancy_cents: 0,
  max_drawdown_cents: 300, max_drawdown_pct: 0.3, fees_cents: 5, signals: trades, entries_rejected: 1, rejection_reasons: {}, exit_reasons: {},
  pnl_by_symbol_cents: {}, sessions: 5, halted_days: 0,
})
const seg = (id: string, net: number, trades: number): ComparisonSegment => ({
  run_id: id, from: '2026-11-02', to: '2026-11-13', params_hash: 'h', metrics: metrics(net, trades),
  equity: [{ time: '2026-11-02T21:00:00Z', equity_cents: 100000 }, { time: '2026-11-13T21:00:00Z', equity_cents: 100000 + net }],
})

describe('ComparisonDetail', () => {
  it('shows walk-forward results side by side and marks the AI check unavailable', async () => {
    const c: Comparison = {
      id: 'cmp_1', name: 'Presets', created_at: '2026-12-20T00:00:00Z', duration_ms: 4200,
      request: { symbols: ['SPY'], from: '2026-11-02', to: '2026-11-27', variants: ['conservative', 'aggressive'], oos_pct: 30, ai_compare: true },
      rows: [
        { variant: 'conservative', label: 'Conservative', in_sample: seg('bt_1', 120, 4), out_of_sample: seg('bt_3', 80, 2) },
        { variant: 'aggressive', label: 'Aggressive', in_sample: seg('bt_2', 450, 9), out_of_sample: seg('bt_4', -310, 6) },
      ],
      split: { oos_pct: 30, in_from: '2026-11-02', in_to: '2026-11-18', out_from: '2026-11-19', out_to: '2026-11-27', in_sessions: 13,
        out_sessions: 6, selected: 'aggressive', rule: 'best in-sample net P&L (ties: smaller drawdown)' },
      ai: { available: false, reason: 'No stored local-AI reviews exist for signals in this period.', stored_reviews: 0 },
      warnings: ['Aggressive won in-sample but lost money out-of-sample: its in-sample edge did not hold up.'],
    }
    stubApi({ '/backtests/comparisons/cmp_1': c })
    const onOpenRun = vi.fn()
    render(<ComparisonDetail id="cmp_1" onOpenRun={onOpenRun} />)
    expect(await screen.findByText('Presets')).toBeInTheDocument()
    expect(screen.getByText('Picked in-sample')).toBeInTheDocument()
    expect(screen.getByText(/its in-sample edge did not hold up/)).toBeInTheDocument()
    expect(screen.getByText('6 sessions never used to choose')).toBeInTheDocument()
    expect(screen.getByText('No AI comparison for this period')).toBeInTheDocument()
    expect(screen.getByText('Unavailable')).toBeInTheDocument()
    expect(screen.getByTestId('pnl-bars')).toHaveTextContent('in-sample +$4.50')
    const row = screen.getAllByRole('row').find((r) => r.textContent?.startsWith('Aggressive'))!
    expect(within(row).getByText('No')).toBeInTheDocument() // did not hold up
    fireEvent.click(within(row).getAllByRole('button', { name: 'Open run details' })[1])
    expect(onOpenRun).toHaveBeenCalledWith('bt_4')
  })

  it('compares the AI gate with strategy only when stored reviews exist', async () => {
    const c: Comparison = {
      id: 'cmp_2', name: 'AI', created_at: '2026-12-20T00:00:00Z', duration_ms: 1000,
      request: { symbols: ['SPY'], from: '2026-11-02', to: '2026-11-13', variants: ['current'], ai_compare: true },
      rows: [{ variant: 'current', label: 'Current settings', full: seg('bt_5', 200, 5) }],
      ai: { available: true, reason: '4 of 5 entry signals had a stored AI review (2 vetoed).', stored_reviews: 7,
        without_ai: seg('bt_5', 200, 5), with_ai: { ...seg('bt_6', 260, 3), metrics: { ...metrics(260, 3), ai_gate: { reviewed: 4, vetoed: 2, missing: 1 } } } },
      warnings: [],
    }
    stubApi({ '/backtests/comparisons/cmp_2': c })
    render(<ComparisonDetail id="cmp_2" onOpenRun={() => undefined} />)
    const ai = await screen.findByTestId('ai-compare')
    expect(within(ai).getByText('7 stored reviews')).toBeInTheDocument()
    expect(within(ai).getByText(/2 vetoed/)).toBeInTheDocument()
    expect(within(ai).getByText('+$2.60')).toBeInTheDocument()
    expect(screen.getByText('Side by side')).toBeInTheDocument()
  })
  it('adds up several held-out periods and follows the pick', async () => {
    const fold = (from: string, to: string) => ({ oos_pct: 30, in_from: '2026-09-01', in_to: '2026-10-01', out_from: from, out_to: to, in_sessions: 20, out_sessions: 9,
      selected: 'rising_stop', rule: 'best in-sample net P&L (ties: smaller drawdown)' })
    const held = { net_pnl_cents: 250, trades: 6, periods: 2, profitable_periods: 1, without_best_cents: -150 }
    const c: Comparison = {
      id: 'cmp_3', name: 'Rolling', created_at: '2026-12-20T00:00:00Z', duration_ms: 1000,
      request: { symbols: ['SPY'], from: '2026-09-01', to: '2026-10-30', variants: ['rising_stop'], oos_pct: 30, folds: 2 },
      rows: [{ variant: 'rising_stop', label: 'Current + rising stop', held_out: held,
        folds: [{ in_sample: seg('a', 1, 1), out_of_sample: seg('bt_h1', 400, 3) }, { in_sample: seg('b', 1, 1), out_of_sample: seg('bt_h2', -150, 3) }] }],
      folds: [fold('2026-10-02', '2026-10-14'), fold('2026-10-15', '2026-10-27')], walk_forward: held, warnings: [],
    }
    stubApi({ '/backtests/comparisons/cmp_3': c })
    const onOpenRun = vi.fn()
    render(<ComparisonDetail id="cmp_3" onOpenRun={onOpenRun} />)
    const sum = await screen.findByTestId('walk-forward-rolling')
    expect(sum).toHaveTextContent('+$2.50')
    expect(sum).toHaveTextContent('1 of 2')
    const row = screen.getAllByRole('row').find((r) => r.textContent?.startsWith('Current + rising stop'))!
    expect(within(row).getAllByLabelText('Picked in-sample')).toHaveLength(2)
    fireEvent.click(within(row).getAllByRole('button', { name: 'Open run details' })[1])
    expect(onOpenRun).toHaveBeenCalledWith('bt_h2')
    expect(screen.getByTestId('pnl-bars')).toHaveTextContent('1 of 2 periods in profit')
  })
})
