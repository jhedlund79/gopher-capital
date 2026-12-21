import type { Trade } from '@/types/api'

// Shared API fixtures for component tests and the Playwright mock backend.
export const simView = {
  session: {
    id: 'sim_1', name: '', status: 'running', starting_capital_cents: 100000, duration_days: 30, market_data_feed: 'iex',
    started_at: '2026-12-21T14:35:00Z', ends_at: '2027-01-20T14:35:00Z',
  },
  account: { id: 'acct_1', starting_cash_cents: 100000, cash_cents: 79990, realized_pnl_cents: 177, fees_cents: 3 },
  valuation: {
    cash_cents: 79990, positions_value_cents: 20200, equity_cents: 100190, unrealized_pnl_cents: 190, realized_pnl_cents: 177,
    positions: [
      { symbol: 'AAPL', qty: 2, cost_basis_cents: 20010, stop_cents: 9900, target_cents: 10300, opened_at: '2026-12-21T15:00:00Z',
        mark: 101, mark_source: 'quote', market_value_cents: 20200, unrealized_pnl_cents: 190 },
    ],
  },
  day: { date: '2026-12-21', start_equity_cents: 100000, halted: false },
  day_pnl_cents: 190, trades_today: 2, open_orders: 0, market_open: true,
  limits: { max_open_positions: 2, max_exposure_cents: 50000, max_position_value_cents: 25000, risk_per_trade_min_cents: 300,
    risk_per_trade_max_cents: 500, daily_loss_limit_cents: 1000, max_trades_per_day: 3 },
  execution: { slippage_bps: 5, min_slippage_cents: 1, commission_cents: 0, sell_fee_bps: 0.3, partial_fills: true,
    fallback_spread_bps: 20, eod_exit_minutes: 10 },
  feed: 'iex',
}

export const trades = [
  { id: 1, symbol: 'MSFT', qty: 1, entry_price: 400.12, exit_price: 398.61, net_pnl_cents: -152, fees_cents: 1,
    exit_reason: 'end_of_day', closed_at: '2026-12-21T20:52:00Z', strategy: 'momentum' },
  { id: 2, symbol: 'NVDA', qty: 1, entry_price: 140.05, exit_price: 143.35, net_pnl_cents: 329, fees_cents: 1,
    exit_reason: 'target', closed_at: '2026-12-21T17:10:00Z', strategy: 'orb' },
]

export const fills = [
  { id: 3, order_id: 'ord_3', symbol: 'AAPL', side: 'buy', qty: 2, price_cents: 10005, fee_cents: 0, slippage_cents: 10,
    price_source: 'quote', filled_at: '2026-12-21T15:00:00Z' },
]

export const orders = [
  { id: 'ord_3', client_order_id: 'entry|x', symbol: 'AAPL', side: 'buy', type: 'market', qty: 2, filled_qty: 2,
    avg_fill_price_cents: 10005, fees_cents: 0, status: 'filled', intent: 'entry', reason: 'signal', created_at: '2026-12-21T15:00:00Z' },
  { id: 'ord_4', client_order_id: 'entry|y', symbol: 'META', side: 'buy', type: 'market', qty: 1, filled_qty: 0,
    avg_fill_price_cents: 0, fees_cents: 0, status: 'rejected', reject_reason: 'insufficient buying power', intent: 'entry',
    reason: 'signal', created_at: '2026-12-21T15:20:00Z' },
]

export const events = [
  { id: 1, occurred_at: '2026-12-21T16:00:00Z', kind: 'entry_rejected', symbol: 'TSLA', blocking: true,
    message: 'ai_gate: AI recommends HOLD (0.55)' },
]

/** A deterministic, realistic-looking backtest result (no randomness). */
export function backtestResult() {
  const syms = ['SPY', 'QQQ', 'AAPL', 'NVDA', 'MSFT']
  const reasons = ['target', 'strategy_exit', 'stop', 'end_of_day', 'strategy_exit', 'stop', 'target']
  const trades: Trade[] = []
  const equity: { time: string; equity_cents: number }[] = []
  let eq = 100000
  const day0 = Date.parse('2026-11-02T14:30:00Z')
  let id = 1
  for (let d = 0; d < 20; d++) {
    const open = day0 + (d + 2 * Math.floor(d / 5)) * 86_400_000
    for (let k = 0; k < 13; k++) {
      eq += Math.round(Math.sin((d * 13 + k) / 7) * 35 + Math.cos(k / 2) * 12 + 4)
      equity.push({ time: new Date(open + k * 1_800_000).toISOString(), equity_cents: eq })
    }
    if (d % 3 !== 2) {
      const reason = reasons[(d * 5 + id) % reasons.length]
      const pnl = reason === 'stop' ? -310 - ((d * 37) % 120) : reason === 'target' ? 520 + ((d * 53) % 140) : ((d * 97) % 400) - 150
      const entry = 100 + ((d * 31) % 300) + 0.37
      trades.push({ id, symbol: syms[(d * 3 + id) % syms.length], qty: 1 + (d % 2), entry_price: entry, exit_price: +(entry + pnl / 100).toFixed(2),
        fees_cents: 1, net_pnl_cents: pnl, exit_reason: reason, strategy: d % 3 === 0 ? 'orb' : 'momentum',
        closed_at: new Date(open + 9_000_000 + (d % 4) * 1_800_000).toISOString() })
      id++
    }
  }
  const net = trades.reduce((s, t) => s + t.net_pnl_cents, 0)
  const wins = trades.filter((t) => t.net_pnl_cents > 0)
  const losses = trades.filter((t) => t.net_pnl_cents <= 0)
  const gw = wins.reduce((s, t) => s + t.net_pnl_cents, 0)
  const gl = -losses.reduce((s, t) => s + t.net_pnl_cents, 0)
  const by = (f: (t: Trade) => string, v: (t: Trade) => number) =>
    trades.reduce<Record<string, number>>((m, t) => ((m[f(t)] = (m[f(t)] ?? 0) + v(t)), m), {})
  const metrics = {
    starting_capital_cents: 100000, final_equity_cents: 100000 + net, net_pnl_cents: net, return_pct: net / 1000,
    trades: trades.length, wins: wins.length, losses: losses.length, win_rate: wins.length / trades.length,
    avg_win_cents: Math.round(gw / wins.length), avg_loss_cents: -Math.round(gl / losses.length), profit_factor: +(gw / gl).toFixed(2),
    expectancy_cents: Math.round(net / trades.length), max_drawdown_cents: 1184, max_drawdown_pct: 1.17, fees_cents: trades.length,
    signals: 41, entries_rejected: 15, rejection_reasons: { max_trades_per_day: 9, max_open_positions: 4, no_duplicate: 2 },
    exit_reasons: by((t) => t.exit_reason, () => 1), pnl_by_symbol_cents: by((t) => t.symbol, (t) => t.net_pnl_cents),
    sessions: 20, halted_days: 0,
    by_strategy: Object.entries(by((t) => t.strategy ?? '', (t) => t.net_pnl_cents)).map(([key, pnl]) => {
      const ts = trades.filter((t) => t.strategy === key)
      const w = ts.filter((t) => t.net_pnl_cents > 0).length
      return { key, trades: ts.length, wins: w, win_rate: +(w / ts.length).toFixed(2), net_pnl_cents: pnl }
    }).sort((a, b) => b.net_pnl_cents - a.net_pnl_cents),
  }
  const request = { name: 'November, momentum + ORB', symbols: syms, from: '2026-11-02', to: '2026-11-27', strategies: ['momentum', 'orb'] }
  return {
    id: 'bt_4f2a9c1d7e03', name: request.name, created_at: '2026-12-20T17:55:00Z', request, timeframe: '5Min', feed: 'iex',
    strategy_id: 'momentum+orb', strategy_version: 1, params_hash: '9c1d7e034f2a+51be0a7c22d9', params: {}, limits: {},
    strategies: [
      { id: 'momentum', name: 'Intraday momentum', version: 1, params_hash: '9c1d7e034f2a' },
      { id: 'orb', name: 'Opening-range breakout', version: 1, params_hash: '51be0a7c22d9' },
    ],
    assumptions: {
      quote_model: 'bid/ask = last completed bar close ± 5.0 bps half spread; decisions at bar close', slippage_bps: 5, sell_fee_bps: 0.3,
      commission_cents: 0, partial_fills: false, ai: 'not replayed: entries decided by strategy and risk rules only',
      starting_capital: 100000, eod_exit_minutes: 10, stop_check: 'bid and completed bar lows since entry (exit no better than the stop)',
      history_sessions: 12,
    },
    metrics: { ...metrics, buy_hold_return_pct: 2.41, buy_hold_pnl_cents: 2410 }, trades, equity, warnings: [], duration_ms: 8421,
    fingerprint: 'a41c9be2d0f37718',
    benchmark: equity.filter((_, i) => i % 13 === 12).map((p, i) => ({ time: p.time, equity_cents: 100000 + Math.round(Math.sin(i / 3) * 900 + i * 120) })),
    buy_hold: Object.fromEntries(syms.map((s, i) => [s, { first_open: 100 + i * 50, last_close: 100 + i * 50 + (i - 2) * 3, return_pct: +((((i - 2) * 3) / (100 + i * 50)) * 100).toFixed(2) }])),
    diagnostics: Object.fromEntries(syms.map((s, i) => [s, { bars_in_range: 1560 - i * 12, scans: 1560, evaluated: 1480 - i * 40,
      entry_signals: 3 + i * 2, skipped: { 'stale data (gap in bars)': 40 + i * 40, 'not enough history': 40 },
      failed_checks: { relative_volume: 900 - i * 30, rsi_band: 700 + i * 20, momentum: 650, trend: 500 } }])),
  }
}

export function backtestList() {
  const r = backtestResult()
  const older = { ...r.metrics, net_pnl_cents: -412, final_equity_cents: 99588, return_pct: -0.41, trades: 9, win_rate: 0.33, max_drawdown_cents: 903 }
  return {
    current: null,
    can_fetch: true,
    default_capital_cents: 100000,
    default_symbols: ['SPY', 'QQQ', 'IWM', 'AAPL', 'MSFT', 'NVDA', 'AMZN', 'META', 'GOOGL', 'AMD', 'TSLA'],
    runs: [
      { id: r.id, name: r.name, created_at: r.created_at, from: r.request.from, to: r.request.to, symbols: r.request.symbols,
        strategy_id: r.strategy_id, params_hash: r.params_hash, metrics: r.metrics },
      { id: 'bt_0b7713aa9e41', name: '', created_at: '2026-12-20T16:20:00Z', from: '2026-10-01', to: '2026-10-31', symbols: ['SPY', 'QQQ'],
        strategy_id: 'momentum', params_hash: '9c1d7e034f2a', metrics: older },
    ],
  }
}
