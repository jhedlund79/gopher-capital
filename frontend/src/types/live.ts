// Mirrors backend/internal/live (GET /api/v1/live, D-057).
export interface LiveState {
  armed: boolean
  armed_at?: string
  armed_by?: string
  cap_cents: number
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
  max_capital_cents: number
  exposure_cents?: number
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
