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
  no_auto_refresh?: boolean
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

export interface LongtermPortfolio {
  active: boolean
  started_at: string
  stopped_at?: string
  capital_cents: number
  benchmark: string
  cash_cents: number
  positions: { symbol: string; cost_cents: number; value_cents: number; stale?: boolean }[]
  basis_date?: string
  pending?: { signal_date: string; generated_at: string; picks: string[]; slots: number; news_errors: number }
  last_date?: string
  points: { date: string; value_cents: number; benchmark_cents: number }[]
  trades: { signal_date: string; trade_date: string; bought: string[]; sold: string[]; turnover: number; cost_cents: number; news_errors: number }[]
  stats: {
    value_cents: number
    return: number
    benchmark_value_cents: number
    benchmark_return: number
    max_drawdown: number
    benchmark_max_drawdown: number
    trading_days: number
    costs_cents: number
  }
}

export interface LongtermStatus {
  running: boolean
  kind?: 'ranking' | 'backtest' | 'portfolio'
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
  portfolio?: LongtermPortfolio | null
  recommendations?: Recommendations | null
}

export interface RecommendationCheck {
  name: 'ranking' | 'method' | 'record' | 'news'
  state: 'for' | 'neutral' | 'against' | 'unknown'
  detail: string
}

export interface Recommendation {
  symbol: string
  rank: number
  close: number
  action: 'buy' | 'watch'
  checks: RecommendationCheck[]
}

/** Past picks over one holding time; returns are fractions. */
export interface PickHorizon {
  months: number
  starts: number
  separate: number
  picks: number
  return: number
  benchmark: number
  list: number
  beat_benchmark: number
  lost: number
}

/** A Buy recommendation followed for 6 months. */
export interface RecommendationCall {
  symbol: string
  benchmark: string
  signal_date: string
  made_at: string
  days: number
  return: number
  benchmark_return: number
  done: boolean
}

export interface Recommendations {
  as_of: string
  stale: boolean
  method: RecommendationCheck
  items: Recommendation[]
  owned: string[]
  horizon?: PickHorizon
  track: { calls: number; followed: number; finished: number; return: number; benchmark: number; beat: number }
  calls: RecommendationCall[]
}
