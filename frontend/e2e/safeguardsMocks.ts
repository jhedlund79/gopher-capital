// Mocked /safeguards responses for the kill switch, reconciliation, broker
// account and live-readiness cards (Settings and Controls).
export const safeguardsView = {
  kill_switch: { engaged: false, flattened: false, source: 'dashboard', at: '2026-12-21T14:00:00Z' },
  reconciliation: { halted: false, problems: [], broker: 'simulator', mismatch_streak: 0, checked_at: '2026-12-21T15:04:00Z', clean_since: '2026-12-21T09:00:00Z' },
  config: { max_order_notional_cents: 25_000, price_collar_bps: 50, max_quote_age_seconds: 30, enforce_settlement: true, flatten_on_kill: false },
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

export function safeguardsFixture(p: string): unknown {
  if (p === '/safeguards') return safeguardsView
  if (p === '/safeguards/readiness') return readiness
  if (p === '/safeguards/kill-switch') return safeguardsView.kill_switch
  return undefined
}
