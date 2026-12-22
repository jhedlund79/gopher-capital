import type { LongtermStats } from '@/types/longterm'

export interface DailyRule {
  id: string
  name: string
  description: string
  symbols: string[]
  slots: number
}

/** Returns are fractions (0.1 = 10%). */
export interface DailyPeriod {
  label: string
  rule: number
  benchmark: number
}

export interface DailyRuleResult extends DailyRule {
  stats: LongtermStats
  final_cents: number
  costs_cents: number
  trades: number
  wins: number
  in_market: number
  halves: DailyPeriod[]
  years: DailyPeriod[]
  verdict: 'beat' | 'calmer' | 'mixed' | 'worse'
  verdict_text: string
  curve: { date: string; value_cents: number }[]
  same_dates?: number
}

export interface DailyIntraday {
  run_id: string
  strategy_id: string
  from: string
  to: string
  sessions: number
  trades: number
  capital_cents: number
  net_pnl_cents: number
  data_cost_cents: number
  return: number
  return_after_data: number
  benchmark?: number
  note?: string
}

export interface DailyBacktest {
  from: string
  to: string
  ran_at: string
  feed: string
  note?: string
  capital_cents: number
  cost_bps: number
  benchmark: string
  benchmark_stats: LongtermStats
  benchmark_final_cents: number
  benchmark_curve: { date: string; value_cents: number }[]
  rules: DailyRuleResult[]
  intraday?: DailyIntraday
  monthly_data_cents: number
  caveats: string[]
}

export interface DailyPaper {
  rule: string
  active: boolean
  started_at: string
  stopped_at?: string
  capital_cents: number
  cash_cents: number
  positions: { symbol: string; since: string; cost_cents: number; paid_cents: number; value_cents: number }[]
  pending?: { signal_date: string; made_at: string; hold: string[] }
  last_date?: string
  points: { date: string; value_cents: number; benchmark_cents: number; invested: boolean }[]
  trades: { symbol: string; bought: string; sold: string; paid_cents: number; got_cents: number; pnl_cents: number }[]
  costs_cents: number
  missed: number // days without a decision in time
}

export interface DailyView {
  available: boolean
  rules: DailyRule[]
  benchmark: string
  status: { running: boolean; kind?: 'backtest' | 'paper'; last_error?: string }
  backtest: DailyBacktest | null
  paper: DailyPaper | null
  symbols?: string[] // of the current strategy
}
