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
    exit_reason: 'end_of_day', closed_at: '2026-12-21T20:52:00Z' },
  { id: 2, symbol: 'NVDA', qty: 1, entry_price: 140.05, exit_price: 143.35, net_pnl_cents: 329, fees_cents: 1,
    exit_reason: 'target', closed_at: '2026-12-21T17:10:00Z' },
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
