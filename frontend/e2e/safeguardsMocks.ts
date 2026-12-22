// Mocked /safeguards responses for the kill switch, reconciliation, broker
// account and live-readiness cards (Settings and Controls).
export const safeguardsView = {
  kill_switch: { engaged: false, flattened: false, source: 'dashboard', at: '2026-12-21T14:00:00Z' },
  reconciliation: { halted: false, problems: [], broker: 'simulator', mismatch_streak: 0, checked_at: '2026-12-21T15:04:00Z', clean_since: '2026-12-21T09:00:00Z' },
  config: { max_order_notional_cents: 25_000, price_collar_bps: 50, max_quote_age_seconds: 30, enforce_settlement: true, flatten_on_kill: false,
    max_weekly_loss_pct: 5, max_drawdown_pct: 10, max_entries_per_minute: 4, max_orders_per_day: 20 },
  loss_limits: { account_id: 'acct_1', peak_equity_cents: 100_620, peak_at: '2026-12-18T20:00:00Z', halted: false, equity_cents: 100_190,
    week_start_equity_cents: 100_400, weekly_loss_pct: 0.21, drawdown_pct: 0.43, orders_today: 4, entries_last_minute: 0, checked_at: '2026-12-21T15:04:00Z' },
  account: {
    source: 'simulator', type: 'cash', multiplier: 1, cash_cents: 98_450, buying_power_cents: 85_210, non_marginable_buying_power_cents: 85_210,
    equity_cents: 100_190, unsettled_proceeds_cents: 13_240, settled_cash_cents: 85_210, blocked: false,
    day_trade: { reported: false, blocked: false, note: 'Cash account: no pattern-day-trader limit, but unsettled proceeds cannot fund new buys.' },
    fetched_at: '2026-12-21T15:04:00Z',
  },
  broker: 'simulator',
  trading_mode: 'simulation',
  live_trading_enabled: false,
}

export const readiness = {
  live_trading_allowed: false,
  summary: 'Informational only. Live trading stays locked until a separate, explicitly authorized phase.',
  met: 3,
  total: 7,
  checked_at: '2026-12-21T15:04:00Z',
  items: [
    { id: 'kill_switch', title: 'Kill switch tested', status: 'met', detail: 'Engaged and released 2026-12-21.' },
    { id: 'reconcile', title: 'Reconciliation clean', status: 'met', detail: 'No mismatches since 09:00.' },
    { id: 'safeguards', title: 'Pre-trade safeguards configured', status: 'met', detail: 'Max notional $250, collar 50 bps, quote age 30 s.' },
    { id: 'paper_broker', title: 'Alpaca paper broker in use', status: 'not_met', detail: 'Set TRADING_MODE=paper and PAPER_BROKER_ENABLED=true.' },
    { id: 'paper_days', title: '30 trading days on paper', status: 'not_met', detail: '0 of 30 paper sessions.' },
    { id: 'drawdown', title: 'Paper drawdown within limits', status: 'not_met', detail: 'Needs paper history.' },
    { id: 'authorization', title: 'Explicit owner authorization for live', status: 'info', detail: 'A separate phase; nothing here enables live trading.' },
  ],
}

export const opsView = {
  healthy: true,
  problems: [],
  checked_at: '2026-12-21T15:02:00Z',
  checks: [
    { name: 'clock', ok: true, critical: true, detail: 'within 0s of Alpaca' },
    { name: 'disk', ok: true, critical: true, detail: '182340 MB free' },
    { name: 'sleep', ok: true, critical: false, detail: 'kept awake by caffeinate (launchd agent)' },
    { name: 'power_restart', ok: true, critical: false, detail: 'restarts after a power failure' },
  ],
  heartbeat: { enabled: true, last_ping: '2026-12-21T15:04:00Z', last_ok: true, healthy: true, summary: 'ok', interval_seconds: 60, fail_url_set: true },
  remote_kill: { enabled: true, connected: true },
  power: { system_sleep_minutes: 0, autorestart: true, known: true },
  caffeinate: true,
}

const calSide = { n: 18, mean_bps: 2.1, median_bps: 1.6, p75_bps: 3.9, p90_bps: 6.2, worst_bps: 11.4, spread_bps: 3.2 }
export const calibration = {
  generated_at: '2026-12-21T15:00:00Z', since: '2026-09-22T15:00:00Z', configured_bps: 5, buy: calSide, sell: calSide, all: calSide,
  recommended_bps: 0, status: 'insufficient_data', min_samples: 30,
  message: 'Not enough measured paper fills yet to judge the slippage setting.', auto: true, effective_bps: 5,
}

export const stops = { enabled: false, active: [], recent: [] }

export const liveView = {
  active: false, dry_run: true, host: 'api.alpaca.markets', state: { armed: false, cap_cents: 0 }, limits: { strategy_cents: 100_000, manual_cents: 100_000 },
  phrase: 'ARM LIVE TRADING WITH $1000.00 AND $1000.00 FOR MY OWN BUYS', can_arm: false,
  blockers: ['TRADING_MODE=live and LIVE_TRADING_ENABLED=true are not both set'], tripwires: [], dry_run_orders: [],
}

export const liveDryRunView = {
  ...liveView, active: true, exposure_cents: 0,
  blockers: ['LIVE_DRY_RUN=true (orders are logged, not sent)', 'Live prices from the consolidated feed (SIP): ALPACA_DATA_FEED=iex'],
  dry_run_orders: [
    { at: '2026-12-21T15:31:00Z', symbol: 'AAPL', side: 'buy', type: 'market', qty: '0.183', client_order_id: 'mt-a1' },
    { at: '2026-12-21T15:31:01Z', symbol: 'AAPL', side: 'sell', type: 'stop', qty: '0.183', stop_price: '268.40', client_order_id: 'mt-stop-a1' },
  ],
}

export function safeguardsFixture(p: string): unknown {
  if (p === '/live') return liveView
  if (p === '/ops') return opsView
  if (p === '/calibration') return calibration
  if (p === '/broker/stops') return stops
  if (p === '/safeguards') return safeguardsView
  if (p === '/safeguards/readiness') return readiness
  if (p === '/safeguards/kill-switch') return safeguardsView.kill_switch
  return undefined
}
