// Fixtures for the product pages (performance, journal, reports, activity, settings).
const session = {
  id: 'sim_demo', name: '30-day run', status: 'running', starting_capital_cents: 100000, duration_days: 30, market_data_feed: 'iex',
  started_at: '2026-12-01T14:00:00Z', ends_at: '2026-12-31T14:00:00Z', created_at: '2026-12-01T14:00:00Z',
}

const symbols = ['NVDA', 'AAPL', 'MSFT', 'AMD', 'META', 'TSLA']
const reasons = ['target', 'stop', 'end_of_day', 'strategy_exit']

function tradeList() {
  const out = []
  let id = 1
  for (let d = 0; d < 14; d++) {
    const day = new Date(Date.UTC(2026, 11, 1 + d + Math.floor(d / 5) * 2))
    for (let k = 0; k < 1 + (d % 3); k++) {
      const open = new Date(day.getTime() + (15 + k * 2) * 3600_000)
      const pnl = Math.round(Math.sin(id * 1.7) * 380 + 60)
      const entry = 100 + ((id * 37) % 300)
      out.push({ id, account_id: 'a', symbol: symbols[id % symbols.length], qty: 1 + (id % 3), entry_order_id: `o${id}e`, exit_order_id: `o${id}x`,
        entry_price: entry, exit_price: +(entry + pnl / 100).toFixed(2), gross_pnl_cents: pnl + 2, fees_cents: 2, net_pnl_cents: pnl,
        exit_reason: reasons[id % reasons.length], strategy: id % 3 === 0 ? 'orb' : 'momentum', opened_at: open.toISOString(), closed_at: new Date(open.getTime() + (20 + (id % 5) * 15) * 60_000).toISOString() })
      id++
    }
  }
  return out
}
const trades = tradeList()

function perf() {
  const byDate = new Map<string, typeof trades>()
  for (const t of trades) {
    const d = t.closed_at.slice(0, 10)
    byDate.set(d, [...(byDate.get(d) ?? []), t])
  }
  let eq = 100000
  const days = []
  const equity = []
  const drawdown = []
  let peak = eq
  for (const [date, ts] of byDate) {
    const start = eq
    for (const t of ts) {
      eq += t.net_pnl_cents
      peak = Math.max(peak, eq)
      equity.push({ time: t.closed_at, equity_cents: eq })
      drawdown.push({ time: t.closed_at, equity_cents: eq - peak })
    }
    const pnl = eq - start
    days.push({ date, start_equity_cents: start, end_equity_cents: eq, pnl_cents: pnl, return_pct: +(pnl / start * 100).toFixed(2), trades: ts.length,
      wins: ts.filter((t) => t.net_pnl_cents > 0).length, losses: ts.filter((t) => t.net_pnl_cents <= 0).length, realized_pnl_cents: pnl,
      fees_cents: ts.length * 2, best_trade_cents: Math.max(...ts.map((t) => t.net_pnl_cents)), worst_trade_cents: Math.min(...ts.map((t) => t.net_pnl_cents)) })
  }
  const wins = trades.filter((t) => t.net_pnl_cents > 0)
  const losses = trades.filter((t) => t.net_pnl_cents <= 0)
  const gw = wins.reduce((a, t) => a + t.net_pnl_cents, 0)
  const gl = -losses.reduce((a, t) => a + t.net_pnl_cents, 0)
  const group = (key: (t: (typeof trades)[0]) => string) => {
    const m = new Map<string, { key: string; trades: number; wins: number; net_pnl_cents: number; win_rate: number }>()
    for (const t of trades) {
      const g = m.get(key(t)) ?? { key: key(t), trades: 0, wins: 0, net_pnl_cents: 0, win_rate: 0 }
      g.trades++
      g.net_pnl_cents += t.net_pnl_cents
      if (t.net_pnl_cents > 0) g.wins++
      g.win_rate = +(g.wins / g.trades).toFixed(2)
      m.set(g.key, g)
    }
    return [...m.values()].sort((a, b) => b.net_pnl_cents - a.net_pnl_cents)
  }
  const sorted = [...trades].sort((a, b) => b.net_pnl_cents - a.net_pnl_cents)
  return {
    starting_capital_cents: 100000, current_equity_cents: eq, net_pnl_cents: eq - 100000, return_pct: +((eq - 100000) / 1000).toFixed(2),
    realized_pnl_cents: eq - 100000, unrealized_pnl_cents: 0, trades: trades.length, wins: wins.length, losses: losses.length,
    win_rate: +(wins.length / trades.length).toFixed(2), avg_win_cents: Math.round(gw / wins.length), avg_loss_cents: -Math.round(gl / losses.length),
    expectancy_cents: Math.round((gw - gl) / trades.length), profit_factor: +(gw / gl).toFixed(2), payoff_ratio: +((gw / wins.length) / (gl / losses.length)).toFixed(2),
    best_trade: sorted[0], worst_trade: sorted[sorted.length - 1], max_drawdown_cents: -Math.min(...drawdown.map((d) => d.equity_cents)),
    max_drawdown_pct: +(-Math.min(...drawdown.map((d) => d.equity_cents)) / 1000).toFixed(2), current_drawdown_cents: -drawdown[drawdown.length - 1].equity_cents,
    fees_cents: trades.length * 2, slippage_cents: trades.length * 9, avg_hold_minutes: 48, max_win_streak: 4, max_loss_streak: 3, trading_days: days.length,
    positive_days: days.filter((d) => d.pnl_cents > 0).length, negative_days: days.filter((d) => d.pnl_cents < 0).length, daily_sharpe: 1.84,
    days, by_symbol: group((t) => t.symbol), by_exit_reason: group((t) => t.exit_reason),
    by_entry_hour: group((t) => `${new Date(t.opened_at).getUTCHours() - 5}:00`), by_strategy: group((t) => t.strategy), equity, drawdown, generated_at: '2026-12-20T18:00:00Z',
  }
}
const stats = perf()

function journalBars(t: (typeof trades)[0]) {
  const out = []
  const start = new Date(t.opened_at).getTime() - 45 * 60_000
  let p = t.entry_price - 0.6
  for (let i = 0; i < 26; i++) {
    const o = p
    const c = +(o + Math.sin(i / 3) * 0.25 + (t.net_pnl_cents > 0 ? 0.08 : -0.05)).toFixed(2)
    out.push({ symbol: t.symbol, timeframe: '5Min', start: new Date(start + i * 300_000).toISOString(), open: o, high: Math.max(o, c) + 0.12, low: Math.min(o, c) - 0.1, close: c, volume: 30000 + i * 700 })
    p = c
  }
  return out
}

function journal(id: number) {
  const t = trades.find((x) => x.id === id) ?? trades[0]
  const checks = [
    ['session_running', 'simulation session running'], ['not_halted', 'trading not halted'], ['market_open', 'regular session open'],
    ['ai_gate', 'AI BUY 0.74'], ['fresh_quote', 'quote usable'], ['max_open_positions', '0 open (max 2)'],
    ['position_size', `${t.qty} shares (limited by max risk per trade; risk/share $1.62)`], ['risk_per_trade_max', 'planned risk $4.86 (max $5.00)'],
  ].map(([name, detail]) => ({ name, passed: true, blocking: true, detail }))
  return {
    trade: t,
    entry_order: { id: t.entry_order_id, symbol: t.symbol, side: 'buy', qty: t.qty, filled_qty: t.qty, status: 'filled', intent: 'entry', reason: 'signal',
      signal_uid: 'sig', stop_cents: Math.round((t.entry_price - 1.62) * 100), target_cents: Math.round((t.entry_price + 3.24) * 100), created_at: t.opened_at },
    fills: [
      { id: 1, order_id: t.entry_order_id, symbol: t.symbol, side: 'buy', qty: t.qty, price_cents: Math.round(t.entry_price * 100), fee_cents: 0, slippage_cents: 5, price_source: 'quote', filled_at: t.opened_at },
      { id: 2, order_id: t.exit_order_id, symbol: t.symbol, side: 'sell', qty: t.qty, price_cents: Math.round(t.exit_price * 100), fee_cents: 2, slippage_cents: 5, price_source: 'quote', filled_at: t.closed_at },
    ],
    signal: { id: 9, uid: 'sig', strategy_id: 'momentum', symbol: t.symbol, timeframe: '5Min', bar_start: t.opened_at, generated_at: t.opened_at, action: 'ENTER_LONG',
      score: 0.72, price: t.entry_price, stop: t.entry_price - 1.62, target: t.entry_price + 3.24, status: 'executed',
      indicators: { ema_fast: t.entry_price - 0.3, ema_slow: t.entry_price - 0.9, rsi: 61.4, atr: 1.08, vwap: t.entry_price - 0.42, roc: 0.0041, rel_volume: 2.3 },
      reasons: [['trend', 'EMA9 above EMA21'], ['rsi_band', 'RSI 61.4 within 50–70'], ['momentum', 'ROC 0.41% ≥ 0.20%'], ['relative_volume', '2.3× normal volume'], ['above_vwap', 'price above session VWAP'], ['time_window', 'inside the entry window']]
        .map(([name, detail]) => ({ name, passed: true, detail })) },
    analysis: { id: 4, symbol: t.symbol, provider: 'ollama', model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', prompt: '', response_raw: '', valid: true,
      recommendation: { symbol: t.symbol, action: 'BUY', confidence: 0.74, reasoning: 'Clean higher-low structure above VWAP with expanding volume; the stop sits below the morning range so the reward-to-risk is about 2:1.', risk_flags: ['extended from open', 'sector strength'], suggested_holding_period: 'intraday' },
      latency_ms: 4210, prompt_tokens: 1800, completion_tokens: 120, created_at: t.opened_at },
    risk_events: [{ id: 3, occurred_at: t.opened_at, kind: 'entry_accepted', symbol: t.symbol, blocking: false, message: `buy ${t.qty} at ~$${t.entry_price.toFixed(2)}, planned risk $4.86`, details: { checks } }],
    bars: journalBars(t), hold_minutes: (new Date(t.closed_at).getTime() - new Date(t.opened_at).getTime()) / 60000,
    return_pct: t.net_pnl_cents / (t.entry_price * t.qty), r_multiple: t.net_pnl_cents / 486, notes: [],
  }
}

function activity() {
  const items = []
  const base = Date.parse('2026-12-19T20:55:00Z')
  const rows: [string, string, string, string, 'info' | 'warn' | 'critical'][] = [
    ['order', 'filled', 'NVDA', 'SELL 2 NVDA (exit, target) filled 2 @ 143.35', 'info'],
    ['ai', 'BUY', 'NVDA', 'qwen3.8:27b: BUY (74%) Clean higher-low structure above VWAP with expanding volume', 'info'],
    ['signal', 'ENTER_LONG', 'NVDA', 'ENTER_LONG NVDA @ 140.05 score 0.72 → executed', 'info'],
    ['risk', 'entry_rejected', 'META', 'ai_gate: AI recommends HOLD (0.55)', 'warn'],
    ['alert', 'trade', '', 'Bought NVDA: 2 NVDA at $140.05', 'info'],
    ['risk', 'daily_loss_halt', '', 'daily loss -$10.12 reached the $10.00 limit', 'critical'],
    ['settings', 'update', '', 'Settings update (risk)', 'info'],
    ['system', 'startup', '', 'Startup', 'info'],
    ['security', 'auth_denied', '', 'Refused POST /api/v1/simulation/start (invalid_token)', 'warn'],
  ]
  for (let i = 0; i < 27; i++) {
    const [category, action, symbol, summary, severity] = rows[i % rows.length]
    items.push({ id: `x:${i}`, time: new Date(base - i * 47 * 60_000).toISOString(), category, action, symbol, summary, severity })
  }
  return items
}

function daily() {
  return [...stats.days].reverse().map((d, i) => ({
    session_id: 'sim_demo', date: d.date, day: d, cumulative_pnl_cents: d.end_equity_cents - 100000,
    trades: trades.filter((t) => t.closed_at.startsWith(d.date)), signals: d.trades + 2, ai_vetoes: i % 3, risk_rejections: i % 2,
    halted: i === 4, risk_events: [], headline: `${d.pnl_cents >= 0 ? 'Up' : 'Down'} $${Math.abs(d.pnl_cents / 100).toFixed(2)} (${d.return_pct >= 0 ? '+' : ''}${d.return_pct.toFixed(2)}%) on ${d.trades} trade${d.trades === 1 ? '' : 's'}, ${d.wins} won${i === 4 ? '; daily loss limit halted trading' : ''}`,
  }))
}

const final = {
  session, generated_at: '2026-12-20T18:00:00Z', complete: false, stats,
  strategy: { strategies: ['momentum@v1/3f9a2c1d', 'orb@v1/51be0a7c'], entry_signals: 61, exit_signals: 12, executed: 27, signal_outcomes: { executed: 27, ai_reviewed: 18, rejected_risk: 9, ignored: 7 },
    by_strategy: stats.by_strategy.map((g, i) => ({ strategy: g.key, entry_signals: [38, 23][i] ?? 0, exit_signals: [9, 3][i] ?? 0, executed: g.trades, trades: g.trades, wins: g.wins, win_rate: g.win_rate, net_pnl_cents: g.net_pnl_cents })) },
  ai: { models: [{ model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', analyses: 61, valid_rate: 0.98, avg_latency_ms: 4300, avg_confidence: 0.66, buys: 34, sells: 0, holds: 22, no_actions: 4 }],
    analyses: 61, invalid: 1, vetoes: 18, approved: 34, approved_trades: 27, approved_trades_wins: 15, approved_trades_pnl_cents: stats.net_pnl_cents },
  risk: { rejections: 27, rejections_by_rule: { ai_gate: 18, max_trades_per_day: 5, max_open_positions: 4 }, halts: [], halted_days: 1 },
  data_quality: { feed: 'iex', fills: 54, fallback_priced_fills: 2, notes: ['Prices come from the free IEX feed (a small share of US volume): bars can have gaps and quotes can be wider or staler than the consolidated tape.', '2 fills were priced from the latest bar plus an assumed spread because no fresh quote was available.', 'Fills are simulated: slippage, fees and partial fills follow the configured execution model, not a real order book.'] },
  baseline: { backtest_id: 'bt_1', net_pnl_cents: Math.round(stats.net_pnl_cents * 0.62), return_pct: +(stats.return_pct * 0.62).toFixed(2), trades: 41, win_rate: 0.49, profit_factor: 1.21, max_drawdown_cents: 2210, note: '' },
  disclaimers: ['Interim report: the session is still running.', 'This is a simulation with virtual money. Results do not include real market impact or real broker behaviour.', 'A profitable 30-day result is not evidence of long-term profitability: the sample is small and market regimes change.'],
}

const risk = { max_open_positions: 2, max_exposure_cents: 50000, max_position_value_cents: 25000, risk_per_trade_min_cents: 300, risk_per_trade_max_cents: 500, daily_loss_limit_cents: 1000, max_trades_per_day: 3 }
const screenerCfg = { enabled: true, max_picks: 10, min_price: 5, max_price: 0, max_change_pct: 40, sources: ['most_active', 'gainers'], exclude: ['TQQQ', 'SOXL'] }
const protection = { rising_stop: false, rising_stop_start_r: 1, rising_stop_distance_r: 1, limit_similar: false, max_correlation: 0.7 }
const settings = {
  values: { symbols: ['SPY', 'QQQ', 'IWM', 'AAPL', 'MSFT', 'NVDA', 'AMZN', 'META', 'GOOGL', 'AMD', 'TSLA'], risk, ai: { mode: 'gate', model: 'qwen3.8:27b', min_confidence: 0.6, shadow_models: ['gemma3:12b', 'llama3.2:3b'] },
    alerts: { desktop: true, ntfy_server: 'https://ntfy.sh', ntfy_topic: '', events: [] }, screener: screenerCfg, protection },
  defaults: { symbols: ['SPY'], risk, ai: { mode: 'gate', model: 'qwen3.8:27b', min_confidence: 0.6 }, alerts: { desktop: true, ntfy_server: 'https://ntfy.sh', ntfy_topic: '', events: [] }, screener: { ...screenerCfg, exclude: [] }, protection },
  overridden: { symbols: true, risk: false, ai: false, alerts: false, screener: true, protection: false }, bounds: { MaxExposure: 100000, MaxSymbols: 50, MaxUniverse: 60 },
  alert_events: ['trade', 'risk_halt', 'emergency', 'data_stale', 'ai_down', 'session', 'daily_summary', 'monthly_report', 'health'], live_trading_enabled: false, trading_mode: 'simulation',
}

const strategies = { strategies: [{ id: 'momentum', retired: 'Retired on 2026-12-23: in the 2026 backtest it made almost nothing even without trading costs, and lost 24.9% with them.', name: 'Intraday momentum', description: 'Long-only intraday momentum with EMA trend, RSI band, relative volume and VWAP filters.', version: 1, active: true, enabled: true,
  params: { ema_fast: 9, ema_slow: 21, rsi_period: 14, rsi_min: 50, rsi_max: 70, rsi_exit: 80, atr_period: 14, momentum_bars: 6, momentum_min: 0.002, relvol_lookback: 10, relvol_min: 1.5, require_above_vwap: true, min_price: 5, no_entry_first_minutes: 15, no_entry_last_minutes: 30, stop_atr: 1.5, target_atr: 3, exit_below_ema_fast: true, exit_below_vwap: true, exit_minutes_before_close: 10 },
  defaults: { ema_fast: 9, ema_slow: 21, rsi_period: 14, rsi_min: 50, rsi_max: 70, rsi_exit: 80, atr_period: 14, momentum_bars: 6, momentum_min: 0.002, relvol_lookback: 10, relvol_min: 1.5, require_above_vwap: true, min_price: 5, no_entry_first_minutes: 15, no_entry_last_minutes: 30, stop_atr: 1.5, target_atr: 3, exit_below_ema_fast: true, exit_below_vwap: true, exit_minutes_before_close: 10 },
  params_hash: '3f9a2c1d7e', warmup_bars: 30 },
{ id: 'orb', name: 'Opening-range breakout', description: 'Long-only opening-range breakout: buys the first close above the opening range plus a buffer, optionally on a volume surge, before a cutoff time. Stop at the range low (or an ATR multiple), target a multiple of the risk, flat before the close.', version: 1, active: true, enabled: true,
  params: { range_minutes: 15, breakout_buffer_pct: 0.001, volume_confirm: true, volume_mult: 1.5, max_range_pct: 0.04, stop_mode: 'range', stop_atr: 1.5, atr_period: 14, target_r: 2.5, entry_cutoff_minutes: 120, min_price: 5, exit_minutes_before_close: 10 },
  defaults: { range_minutes: 15, breakout_buffer_pct: 0.001, volume_confirm: true, volume_mult: 1.5, max_range_pct: 0.04, stop_mode: 'range', stop_atr: 1.5, atr_period: 14, target_r: 2, entry_cutoff_minutes: 120, min_price: 5, exit_minutes_before_close: 10 },
  params_hash: '51be0a7c22', warmup_bars: 15 }] }

const alerts = { alerts: [
  { id: 1, time: '2026-12-21T15:01:00Z', kind: 'trade', title: 'Bought NVDA', body: '2 NVDA at $140.05', priority: 'default', channels: ['dashboard', 'desktop'] },
  { id: 2, time: '2026-12-21T16:40:00Z', kind: 'risk_halt', title: 'Trading halted for today', body: 'daily loss -$10.12 reached the $10.00 limit', priority: 'high', channels: ['dashboard', 'desktop'] },
] }

const picks = [
  { symbol: 'PLTR', rank: 1, score: 1.94, price: 78.7, volume: 61_200_000, trade_count: 410_000, percent_change: 8.4, reasons: ['#4 most active by volume (61.2M shares)', '#2 top gainer (+8.4%)'] },
  { symbol: 'SOFI', rank: 2, score: 0.96, price: 14.32, volume: 88_400_000, trade_count: 300_000, reasons: ['#3 most active by volume (88.4M shares)'] },
  { symbol: 'SMCI', rank: 3, score: 0.93, price: 41.05, percent_change: 6.1, reasons: ['#3 top gainer (+6.1%)'] },
  { symbol: 'INTC', rank: 4, score: 0.9, price: 22.6, volume: 52_000_000, trade_count: 180_000, reasons: ['#6 most active by volume (52.0M shares)'] },
  { symbol: 'RIVN', rank: 5, score: 0.86, price: 16.4, volume: 41_900_000, trade_count: 150_000, reasons: ['#8 most active by volume (41.9M shares)'] },
]
const screener = {
  available: true, config: screenerCfg, running: false, next_run: 'today 09:50 ET',
  last: { date: '2026-12-21', phase: 'premarket', ran_at: '2026-12-21T14:20:02Z', data_as_of: '2026-12-18T21:00:00Z', candidates: 74, picks,
    rejected: [{ symbol: 'TQQQ', reason: 'on your exclude list' }, { symbol: 'SNDL', reason: 'price $1.84 is below the $5.00 minimum' },
      { symbol: 'MOON', reason: 'moved +142%, above the 40% limit' }, { symbol: 'ABCD', reason: 'not on a listed exchange (OTC)' }], config: screenerCfg },
  universe: { pinned: settings.values.symbols, picks: picks.map((p) => p.symbol), positions: ['NVDA'], effective: [...settings.values.symbols, ...picks.map((p) => p.symbol)] },
}

const ind = (close: number, rsi: number, rv: number, mom: number, vwap: number) => ({ close, rsi, relative_volume: rv, momentum: mom, vwap })
const scan = { ran_at: '2026-12-21T16:55:00Z', live: true, session_date: '2026-12-21', strategy_id: 'momentum', params_hash: '3f9a2c1d7e', timeframe: '5Min',
  symbols: [
    { symbol: 'NVDA', new_signal: false, evaluation: { symbol: 'NVDA', price: 141.2, action: 'HOLD', score: 0.4, indicators: ind(141.2, 61.2, 1.3, 0.003, 140.6), entry_checks: [{ name: 'relative_volume', passed: false }], exit_checks: [] } },
    { symbol: 'PLTR', new_signal: true, evaluation: { symbol: 'PLTR', price: 79.1, action: 'ENTER_LONG', score: 0.78, indicators: ind(79.1, 64.8, 2.4, 0.006, 78.2), entry_checks: [], exit_checks: [], note: 'all entry checks passed' } },
    { symbol: 'SOFI', new_signal: false, evaluation: { symbol: 'SOFI', price: 14.3, action: 'HOLD', score: 0.2, indicators: ind(14.3, 48.1, 1.1, -0.001, 14.4), entry_checks: [{ name: 'rsi_band', passed: false }], exit_checks: [] } },
    { symbol: 'SPY', new_signal: false, evaluation: { symbol: 'SPY', price: 601.3, action: 'HOLD', score: 0.3, indicators: ind(601.3, 55, 0.9, 0.001, 600.9), entry_checks: [{ name: 'relative_volume', passed: false }], exit_checks: [] } },
  ] }

const profitCheck = { session_id: 'sim_1', interim: true, passed: false, summary: 'Not proven yet: the run has to finish first.', days: 12, trades: 24,
  starting_capital_cents: 100_000, net_pnl_cents: 1_240, data_cost_cents: 3_904, net_after_costs_cents: -2_664, benchmark: 'SPY', benchmark_pnl_cents: 610, break_even_monthly_pct: 9.9,
  items: [
    { id: 'finished', title: 'A run of at least 30 days', status: 'not_met', detail: 'No run of 30 days has finished yet. These are interim numbers after 12 days.' },
    { id: 'enough_trades', title: 'At least 30 closed trades', status: 'not_met', detail: '24 closed trades. Fewer than 30 says little about whether the strategy works.' },
    { id: 'profit', title: 'Profit after trading costs and market data', status: 'not_met', detail: '$12.40 after spread, slippage and fees, less $39.04 of market data ($99.00 a month) = -$26.64.' },
    { id: 'beats_benchmark', title: 'Better than holding SPY', status: 'not_met', detail: '-$26.64 after costs, against $6.10 from holding SPY over the same days (dividends left out).' },
    { id: 'luck', title: 'Could it be luck?', status: 'info', detail: 'A strategy with no edge would average this much per trade or more about 31% of the time. Below 5% is good evidence; most 30-day runs cannot show that.' },
  ] }

/** Returns a fixture for a product endpoint, or undefined. */
export function productFixture(p: string, url: URL): unknown {
  if (p === '/sessions') return { sessions: [session, { ...session, id: 'sim_old', name: 'Trial run', status: 'completed', started_at: '2026-11-01T14:00:00Z' }] }
  if (p === '/performance') return { session, stats }
  if (p === '/performance/profit-check') return profitCheck
  if (/^\/trades\/\d+\/journal$/.test(p)) return journal(Number(p.split('/')[2]))
  if (p === '/trades' && url.searchParams.get('limit') === '1000') return { trades: [...trades].reverse(), fills: [] }
  if (p === '/activity') return { items: activity().filter((i) => !url.searchParams.get('q') || i.summary.toLowerCase().includes(url.searchParams.get('q')!.toLowerCase())) }
  if (p === '/reports/daily') return { session, days: daily() }
  if (p === '/reports/final') return { stored: false, report: final }
  if (p === '/settings') return settings
  if (p === '/strategies') return strategies
  if (p === '/screener') return screener
  if (p === '/scanner') return { scan }
  if (p === '/alerts') return alerts
  if (p === '/backups') return { backups: [{ name: 'gopher-capital-20261219-213000.db', size_bytes: 4_200_000, created_at: '2026-12-19T21:30:00Z' }] }
  return undefined
}
