// Fixtures for risk-appetite profiles and backtest comparisons.
import { backtestList, backtestResult } from '../src/test/fixtures'

const risk = {
  conservative: { max_open_positions: 1, max_exposure_cents: 25000, max_position_value_cents: 20000, risk_per_trade_min_cents: 150, risk_per_trade_max_cents: 250, daily_loss_limit_cents: 500, max_trades_per_day: 2 },
  balanced: { max_open_positions: 2, max_exposure_cents: 50000, max_position_value_cents: 25000, risk_per_trade_min_cents: 300, risk_per_trade_max_cents: 500, daily_loss_limit_cents: 1000, max_trades_per_day: 3 },
  aggressive: { max_open_positions: 3, max_exposure_cents: 90000, max_position_value_cents: 35000, risk_per_trade_min_cents: 400, risk_per_trade_max_cents: 500, daily_loss_limit_cents: 2000, max_trades_per_day: 5 },
}
export type ProfileId = keyof typeof risk
type Id = ProfileId

const params: Record<Id, Record<string, number>> = {
  conservative: { rsi_min: 55, rsi_max: 68, momentum_min: 0.003, relvol_min: 2, no_entry_first_minutes: 30, no_entry_last_minutes: 45, stop_atr: 1.25, target_atr: 2.5 },
  balanced: {},
  aggressive: { rsi_min: 45, rsi_max: 75, rsi_exit: 85, momentum_min: 0.001, relvol_min: 1.2, no_entry_first_minutes: 10, no_entry_last_minutes: 20, stop_atr: 2, target_atr: 3.5 },
}
const defaults: Record<string, number> = { rsi_min: 50, rsi_max: 70, rsi_exit: 80, momentum_min: 0.002, relvol_min: 1.5, no_entry_first_minutes: 15, no_entry_last_minutes: 30, stop_atr: 1.5, target_atr: 3 }

const meta: Record<Id, { name: string; summary: string; highlights: string[] }> = {
  conservative: { name: 'Conservative', summary: 'Fewer, higher-quality entries with small positions and a tight daily loss limit.',
    highlights: ['One position at a time, at most $250 invested', 'Risk $2.50 per trade, stop for the day after −$5', 'Stricter entry filters: stronger momentum and volume, no entries in the first 30 or last 45 minutes', 'Tighter stop (1.25 ATR) and nearer target (2.5 ATR)'] },
  balanced: { name: 'Balanced', summary: 'The plan defaults: two positions, half the account invested at most, $5 risk per trade.',
    highlights: ['Up to two positions, at most $500 invested', 'Risk $3–$5 per trade, stop for the day after −$10', 'Default entry filters (RSI 50–70, 0.2% momentum, 1.5× relative volume)', 'Stop 1.5 ATR, target 3 ATR'] },
  aggressive: { name: 'Aggressive', summary: 'More and larger positions with looser entry filters. Per-trade risk stays at the $5 hard cap.',
    highlights: ['Up to three positions, at most $900 invested (never above the $1,000 capital)', 'Risk $4–$5 per trade (the $5 cap still applies), stop for the day after −$20', 'Looser entry filters (RSI 45–75, 0.1% momentum, 1.2× relative volume), entries from 10 minutes after the open', 'Wider stop (2 ATR) and farther target (3.5 ATR)'] },
}

export function profilesView(cur: Id = 'balanced') {
  return {
    match: { profile: cur, risk: cur, params: cur },
    profiles: (Object.keys(risk) as Id[]).map((id) => {
      const preview = [
        ...Object.entries(risk[id]).filter(([k, v]) => risk[cur][k as keyof typeof risk.balanced] !== v)
          .map(([k, v]) => ({ section: 'risk', key: k, from: risk[cur][k as keyof typeof risk.balanced], to: v, money: k.endsWith('_cents') })),
        ...Object.entries({ ...defaults, ...params[id] }).filter(([k, v]) => ({ ...defaults, ...params[cur] })[k] !== v)
          .map(([k, v]) => ({ section: 'strategy', key: k, from: ({ ...defaults, ...params[cur] })[k], to: v })),
      ]
      return { id, ...meta[id], risk: risk[id], params: { ...defaults, ...params[id] }, param_changes: params[id], preview, available: true }
    }),
  }
}

function curve(seed: number, drift: number, from: string, days: number) {
  const out = []
  let eq = 100000
  const start = Date.parse(`${from}T21:00:00Z`)
  for (let i = 0; i < days * 4; i++) {
    eq += Math.round(Math.sin((i + seed) / 3.1) * 90 * (1 + seed / 4) + drift)
    out.push({ time: new Date(start + i * 6 * 3_600_000).toISOString(), equity_cents: eq })
  }
  return out
}

function seg(id: string, from: string, to: string, days: number, seed: number, drift: number, trades: number, wins: number) {
  const r = backtestResult()
  const equity = curve(seed, drift, from, days)
  const net = equity[equity.length - 1].equity_cents - 100000
  let peak = 100000
  let dd = 0
  for (const p of equity) {
    peak = Math.max(peak, p.equity_cents)
    dd = Math.max(dd, peak - p.equity_cents)
  }
  return { run_id: id, from, to, params_hash: r.params_hash, equity,
    metrics: { ...r.metrics, net_pnl_cents: net, final_equity_cents: 100000 + net, return_pct: +(net / 1000).toFixed(2), trades, wins, losses: trades - wins,
      win_rate: trades ? wins / trades : 0, profit_factor: 1 + net / 2000, max_drawdown_cents: dd, max_drawdown_pct: +((dd / peak) * 100).toFixed(2), entries_rejected: 3 + seed } }
}

const comparison = {
  id: 'cmp_9f21c4d0aa12', name: 'Presets, November', created_at: '2026-12-20T18:05:00Z', duration_ms: 18_400,
  request: { symbols: ['SPY', 'QQQ', 'AAPL', 'NVDA'], from: '2026-11-02', to: '2026-11-27', variants: ['conservative', 'balanced', 'aggressive'], oos_pct: 30, ai_compare: true },
  rows: [
    { variant: 'conservative', label: 'Conservative', in_sample: seg('bt_c1', '2026-11-02', '2026-11-17', 12, 1, 6, 9, 5), out_of_sample: seg('bt_c2', '2026-11-18', '2026-11-27', 6, 1, 4, 4, 2) },
    { variant: 'balanced', label: 'Balanced', in_sample: seg('bt_b1', '2026-11-02', '2026-11-17', 12, 2, 12, 17, 9), out_of_sample: seg('bt_b2', '2026-11-18', '2026-11-27', 6, 2, 2, 8, 4) },
    { variant: 'aggressive', label: 'Aggressive', in_sample: seg('bt_a1', '2026-11-02', '2026-11-17', 12, 3, 22, 29, 15), out_of_sample: seg('bt_a2', '2026-11-18', '2026-11-27', 6, 3, -18, 14, 5) },
  ],
  split: { oos_pct: 30, in_from: '2026-11-02', in_to: '2026-11-17', out_from: '2026-11-18', out_to: '2026-11-27', in_sessions: 12, out_sessions: 7,
    selected: 'aggressive', rule: 'best in-sample net P&L (ties: smaller drawdown)' },
  ai: { available: false, stored_reviews: 0,
    reason: 'No stored local-AI reviews exist for signals in this period. The AI only reviews signals the forward simulation sees live, and a backtest never calls a model, so this comparison is unavailable.' },
  warnings: ['Aggressive won in-sample but lost money out-of-sample: its in-sample edge did not hold up.'],
}

const windows = [['2026-09-01', '2026-10-06', '2026-10-07', '2026-10-21'], ['2026-09-16', '2026-10-21', '2026-10-22', '2026-11-05'], ['2026-10-01', '2026-11-05', '2026-11-06', '2026-11-20']]
const rollingRow = (variant: string, label: string, seed: number, drifts: number[]) => {
  const folds = windows.map(([a, b, x, y], i) => ({ in_sample: seg(`bt_ri${seed}${i}`, a, b, 25, seed, drifts[i], 20, 11), out_of_sample: seg(`bt_ro${seed}${i}`, x, y, 11, seed + i, drifts[i], 8, 4) }))
  const pnl = folds.map((f) => f.out_of_sample.metrics.net_pnl_cents)
  const net = pnl.reduce((a, b) => a + b, 0)
  return { variant, label, folds, held_out: { net_pnl_cents: net, trades: 24, periods: 3, profitable_periods: pnl.filter((p) => p > 0).length, without_best_cents: net - Math.max(...pnl) } }
}
const rollingRows = [rollingRow('current', 'Current settings', 1, [9, -14, 6]), rollingRow('rising_stop', 'Current + rising stop', 2, [12, -6, 11])]
const rollingComparison = {
  ...comparison, id: 'cmp_rolling', name: 'Rising stop, autumn', request: { ...comparison.request, from: '2026-09-01', to: '2026-11-20', variants: ['current', 'rising_stop'], folds: 3, ai_compare: false },
  rows: rollingRows, split: undefined, ai: undefined, warnings: [],
  folds: windows.map(([in_from, in_to, out_from, out_to]) => ({ oos_pct: 30, in_from, in_to, out_from, out_to, in_sessions: 25, out_sessions: 11, selected: 'rising_stop', rule: 'best in-sample net P&L (ties: smaller drawdown)' })),
  walk_forward: rollingRows[1].held_out,
}

const aiComparison = {
  ...comparison, id: 'cmp_ai', name: 'AI gate, December', request: { ...comparison.request, from: '2026-12-01', to: '2026-12-18', variants: ['current'], oos_pct: 0 },
  rows: [{ variant: 'current', label: 'Current settings', full: seg('bt_n1', '2026-12-01', '2026-12-18', 14, 2, 8, 21, 11) }],
  split: undefined, warnings: [],
  ai: { available: true, stored_reviews: 38, reason: '17 of 21 entry signals had a stored AI review (7 vetoed). Signals without a stored review were decided by the strategy and risk rules alone.',
    without_ai: seg('bt_n1', '2026-12-01', '2026-12-18', 14, 2, 8, 21, 11),
    with_ai: { ...seg('bt_n2', '2026-12-01', '2026-12-18', 14, 1, 11, 14, 9) } },
}

const summary = (c: typeof comparison) => ({ id: c.id, name: c.name, created_at: c.created_at, from: c.request.from, to: c.request.to, symbols: c.request.symbols,
  variants: c.request.variants, oos_pct: c.request.oos_pct, ai_compare: c.request.ai_compare, best: c.request.variants[0] === 'current' ? 'current' : 'conservative' })

/** Returns a fixture for a profile or comparison endpoint, or undefined. */
export function presetFixture(p: string, active: Id = 'balanced'): unknown {
  if (p === '/profiles') return profilesView(active)
  if (p === '/backtests') {
    return { ...backtestList(), comparisons: [summary(comparison), summary(aiComparison as unknown as typeof comparison),
      { ...summary(rollingComparison as unknown as typeof comparison), folds: 3, best: 'rising_stop' }],
      profiles: (Object.keys(meta) as Id[]).map((id) => ({ id, name: meta[id].name, summary: meta[id].summary })) }
  }
  if (p === '/backtests/comparisons/cmp_ai') return aiComparison
  if (p === '/backtests/comparisons/cmp_rolling') return rollingComparison
  if (p.startsWith('/backtests/comparisons/')) return comparison
  return undefined
}
