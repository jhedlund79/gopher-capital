// Safeguard types (GET /api/v1/safeguards, /api/v1/safeguards/readiness).

export interface SafeguardConfig {
  max_order_notional_cents: number
  price_collar_bps: number
  max_quote_age_seconds: number
  enforce_settlement: boolean
  flatten_on_kill: boolean
}

export interface KillSwitch {
  engaged: boolean
  reason?: string
  source?: string
  flattened: boolean
  at?: string
}

export interface ReconcileState {
  halted: boolean
  problems: string[]
  broker: string
  checked_at?: string
  halted_at?: string
  last_mismatch_at?: string
  clean_since?: string
  mismatch_streak: number
}

export interface DayTradeInfo {
  reported: boolean
  pattern_day_trader?: boolean
  count?: number
  blocked: boolean
  note: string
}

export interface AccountSnapshot {
  source: 'simulator' | 'alpaca_paper'
  type: 'cash' | 'margin'
  multiplier: number
  status?: string
  cash_cents: number
  buying_power_cents: number
  non_marginable_buying_power_cents: number
  equity_cents: number
  unsettled_proceeds_cents: number
  settled_cash_cents: number
  blocked: boolean
  blocked_reason?: string
  day_trade: DayTradeInfo
  fetched_at: string
}

export interface SafeguardsView {
  kill_switch: KillSwitch
  reconciliation: ReconcileState
  config: SafeguardConfig
  account?: AccountSnapshot
  account_error?: string
  broker: 'simulator' | 'alpaca_paper'
  trading_mode: string
  live_trading_enabled: boolean
}

export interface ReadinessItem {
  id: string
  title: string
  status: 'met' | 'not_met' | 'info'
  detail: string
}

export interface Readiness {
  live_trading_allowed: false
  summary: string
  met: number
  total: number
  items: ReadinessItem[]
  checked_at: string
}
