// Mirrors backend/internal/live (GET /api/v1/live, D-057).
/** Real money, apart for the strategy and for stocks bought by hand. */
export interface LiveLimits {
  strategy_cents: number
  manual_cents: number
}

export interface LiveState {
  armed: boolean
  armed_at?: string
  armed_by?: string
  cap_cents: number
  manual_cap_cents?: number
  disarmed_at?: string
  disarm_reason?: string
  disarm_source?: 'api' | 'cli' | 'auto' | 'startup'
}

export interface LiveDryRunOrder {
  at: string
  symbol: string
  side: string
  type: string
  qty: string
  limit_price?: string
  stop_price?: string
  client_order_id: string
}

export interface LiveView {
  active: boolean
  dry_run: boolean
  host: string
  state: LiveState
  limits: LiveLimits
  exposure?: LiveLimits
  exposure_error?: string
  phrase: string
  can_arm: boolean
  blockers: string[]
  tripwires: string[]
  dry_run_orders: LiveDryRunOrder[]
}

/** What became of an order by hand. */
export interface LiveOrder {
  status: 'sent' | 'dry_run'
  symbol: string
  qty?: string
  filled_qty?: string
  message: string
}
