// Long-term picks (GET /api/v1/longterm). Research only: nothing here trades.

export interface LongtermWeights {
  momentum: number
  trend: number
  volatility: number
  drawdown: number
}

export interface LongtermConfig {
  universe: string[]
  benchmark: string
  top_n: number
  weights: LongtermWeights
  require_uptrend: boolean
  cost_bps: number
  news_weight: number
  news_veto: boolean
  news_candidates: number
  news_days: number
  holdings: string[]
}

export interface LongtermFactors {
  momentum_12_1: number
  return_1m: number
  trend: number
  volatility: number
  max_drawdown: number
  close: number
}

export interface NewsScore {
  score: number
  red_flag: boolean
  summary: string
  headlines: string[] | null
  model?: string
  error?: string
}

export interface LongtermCandidate {
  symbol: string
  rank: number
  score: number
  price_score: number
  news_adjustment: number
  eligible: boolean
  excluded?: string
  factors: LongtermFactors
  z: LongtermWeights
  reasons: string[]
  news?: NewsScore
}

export interface LongtermHolding extends LongtermCandidate {
  in_top: boolean
  out_of: number
  standing: string
}

export interface LongtermRanking {
  as_of: string
  generated_at: string
  feed: string
  note?: string
  config: LongtermConfig
  top: LongtermCandidate[] | null
  holdings: LongtermHolding[] | null
  all: LongtermCandidate[] | null
  eligible: number
  news_used: boolean
  news_checked: number
  news_errors: number
  benchmark_return_1y: number
  disclaimer: string
}

export interface LongtermStats {
  total_return: number
  cagr: number
  max_drawdown: number
  volatility: number
  sharpe: number
}

export interface LongtermBacktest {
  from: string
  to: string
  benchmark: string
  top_n: number
  cost_bps: number
  strategy: LongtermStats
  benchmark_stats: LongtermStats
  periods_beat: number
  periods: number
  avg_turnover: number
  curve: { date: string; strategy: number; benchmark: number }[]
  rebalances: { signal_date: string; trade_date: string; picks: string[] | null; turnover: number; return: number; benchmark_return: number }[]
  years: { year: number; strategy: number; benchmark: number }[] | null
  news_included: boolean
  caveats: string[]
}

export interface LongtermStatus {
  running: boolean
  kind?: 'ranking' | 'backtest'
  step?: string
  started_at?: string
  last_error?: string
}

export interface LongtermView {
  available: boolean
  ai_ready: boolean
  config: LongtermConfig
  status: LongtermStatus
  ranking: LongtermRanking | null
  backtest: LongtermBacktest | null
}
