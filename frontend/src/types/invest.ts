import type { LongtermStats } from '@/types/longterm'

export type Rebalance = 'none' | 'quarterly' | 'yearly'

/** One stock's share of a mix, in hundredths of a percent. */
export interface MixPart {
  symbol: string
  weight_bps: number
}

export interface Mix {
  id: string
  name: string
  horizon: 'long' | 'medium'
  description: string
  holdings: MixPart[]
  rebalance: Rebalance
}

export interface PaperPosition {
  symbol: string
  since: string
  paid_cents: number
  value_cents: number
  price: number
  stale?: boolean
}

export interface PaperOrder {
  id: number
  symbol: string
  side: 'buy' | 'sell'
  amount_cents: number
  all?: boolean
  placed_at: string
}

export interface PaperTrade {
  date: string
  symbol: string
  side: 'buy' | 'sell'
  amount_cents: number
  price: number
  fee_cents: number
  pnl_cents: number
  reason: 'start' | 'order' | 'rebalance' | 'cancelled'
}

export interface PaperPoint {
  date: string
  value_cents: number
  benchmark_cents: number
}

/** Returns are fractions (0.1 = 10%). */
export interface PaperPortfolio {
  id: number
  name: string
  created_at: string
  capital_cents: number
  cash_cents: number
  positions: PaperPosition[]
  orders: PaperOrder[]
  targets: MixPart[]
  rebalance: Rebalance
  last_date?: string
  ends?: string
  finished?: boolean
  points: PaperPoint[]
  trades: PaperTrade[]
  costs_cents: number
  stats: { value_cents: number; return: number; benchmark_return: number; max_drawdown: number; benchmark_max_drawdown: number }
}

export interface PortfoliosView {
  available: boolean
  /** Buying at the current price works at this moment. */
  market_open?: boolean
  benchmark: string
  cost_bps: number
  mixes: Mix[]
  portfolios: PaperPortfolio[]
  last_error?: string
}

export interface MixSimulation {
  from: string
  to: string
  capital_cents: number
  final_cents: number
  benchmark_final_cents: number
  stats: LongtermStats
  benchmark_stats: LongtermStats
  years: { label: string; return: number; benchmark: number }[]
  curve: PaperPoint[]
  costs_cents: number
  note?: string
}
