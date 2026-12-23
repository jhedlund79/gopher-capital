// Mirrors backend/internal/autoinvest (GET /api/v1/autoinvest, D-077, D-082).
import type { Mix, MixPart } from '@/types/invest'

export interface MonthlyPlan {
  id: number // 0 for a new one
  name: string
  holdings: MixPart[]
  amount_cents: number
  day: number
  on: boolean
}

/** A saved plan with what it holds and does next. */
export interface MonthlyPlanView extends MonthlyPlan {
  value_cents: number
  cost_cents: number
  test: { from: string; to: string; per_year: number; worst_drop: number; benchmark_per_year: number; benchmark_worst_drop: number } | null
  waiting?: string
  next_date?: string
  next_parts: MonthlyPart[]
  month_bought: boolean
}

export interface MonthlyOrder {
  client_id: string
  plan: number
  symbol: string
  side: 'buy' | 'sell'
  qty: string
  created_at: string
  open: boolean
  status: string
  note?: string
  filled_qty: number
  filled_cents: number
}

export interface MonthlyPart {
  symbol: string
  amount_cents: number
  spent_cents: number
  note?: string
}

export interface MonthlyPurchase {
  plan: number
  plan_name: string
  period: string
  started_at: string
  amount_cents: number
  spent_cents: number
  done: boolean
  note?: string
  parts: MonthlyPart[]
}

export interface MonthlyView {
  mode: 'off' | 'paper' | 'live'
  dry_run: boolean
  connected: boolean
  error?: string
  cash_cents: number
  plans: MonthlyPlanView[]
  limit_cents: number // of all plans together
  monthly_cents: number // of all plans, paused ones too
  lock: { armed: boolean; armed_at?: string; disarmed_at?: string; disarm_reason?: string }
  phrase?: string
  can_arm: boolean
  requirements: { title: string; met: boolean; detail: string }[]
  blocked?: string
  problems: string[]
  halted: boolean
  totals: { value_cents: number; cost_cents: number; gain_cents: number; return: number; benchmark_cents: number; benchmark_return: number; realized_cents: number }
  holdings: { plan: number; symbol: string; qty: number; cost_cents: number; value_cents: number }[]
  purchases: MonthlyPurchase[]
  orders: MonthlyOrder[]
  points: { date: string; value_cents: number; cost_cents: number; benchmark_cents: number }[]
  dry_runs: { at: string; plan: number; symbol: string; qty: string; limit_price_cents: number }[]
  market_open: boolean
  benchmark: string
  mixes: Mix[]
}
