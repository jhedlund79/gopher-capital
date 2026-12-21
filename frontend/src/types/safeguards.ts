// Safeguard types (GET /api/v1/safeguards, /api/v1/safeguards/readiness).

export interface SafeguardConfig {
  max_order_notional_cents: number
  price_collar_bps: number
  max_quote_age_seconds: number
  enforce_settlement: boolean
  flatten_on_kill: boolean
  /** Account loss limits (D-043): engage the kill switch and flatten. */
  max_weekly_loss_pct: number
  max_drawdown_pct: number
  /** Runaway-order breaker: engages the kill switch without flattening. */
  max_entries_per_minute: number
  max_orders_per_day: number
}

export interface LossState {
  account_id: string
  peak_equity_cents: number
  peak_at?: string
  armed_at?: string
  halted: boolean
  reason?: string
  halted_at?: string
  equity_cents: number
  week_start_equity_cents: number
  weekly_loss_pct: number
  drawdown_pct: number
  orders_today: number
  entries_last_minute: number
  checked_at?: string
}

export interface ProtectiveStop {
  client_id: string
  account_id: string
  symbol: string
  seq: number
  /** micro-shares */
  qty: number
  stop_cents: number
  status: 'pending' | 'working' | 'done'
  broker_status: string
  filled_qty: number
  note?: string
  created_at: string
  updated_at: string
}

export interface StopsView {
  enabled: boolean
  active: ProtectiveStop[]
  recent: ProtectiveStop[]
}

export interface OpsCheck {
  name: string
  ok: boolean
  detail: string
  critical: boolean
}

export interface OpsView {
  healthy: boolean
  problems: string[] | null
  checks: OpsCheck[] | null
  checked_at?: string
  heartbeat: { enabled: boolean; last_ping?: string; last_ok: boolean; healthy: boolean; summary: string; error?: string; interval_seconds: number; fail_url_set: boolean }
  remote_kill: { enabled: boolean; connected: boolean; error?: string; last_command?: string }
  last_sleep?: { ended: string; duration_ns: number }
  power: { system_sleep_minutes: number; autorestart: boolean; known: boolean }
  caffeinate: boolean
  splits?: { symbol: string; ex_date: string; old_rate: number; new_rate: number; reverse: boolean }[] | null
  /** API request, 5xx and latency counts since the server started. */
  api?: {
    since: string
    requests: number
    server_errors: number
    window: number
    recent_errors: number
    p50_ms: number
    p95_ms: number
    max_ms: number
    last_error?: { at: string; method: string; path: string; status: number }
  }
}

export interface CalibrationSide {
  n: number
  mean_bps: number
  median_bps: number
  p75_bps: number
  p90_bps: number
  worst_bps: number
  spread_bps: number
}

export interface Calibration {
  generated_at: string
  since: string
  configured_bps: number
  buy: CalibrationSide
  sell: CalibrationSide
  all: CalibrationSide
  recommended_bps: number
  status: 'insufficient_data' | 'ok' | 'optimistic'
  min_samples: number
  message: string
  auto: boolean
  effective_bps: number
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
  /** Cash movement drift vs Alpaca (D-045); absent until measured. */
  cash_drift_cents?: number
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
  /** The broker's own type when ACCOUNT_TYPE=cash treats a margin account as cash. */
  broker_type?: 'cash' | 'margin'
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
  loss_limits: LossState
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
  live_trading_allowed: boolean
  summary: string
  met: number
  total: number
  items: ReadinessItem[]
  checked_at: string
}
