// Mirrors backend/internal/api and docs/openapi.yaml.
export interface Health {
  status: 'ok' | 'degraded'
  version: string
  time: string
  database: 'ok' | 'error'
  schema_version: number
  trading_mode: 'simulation'
  live_trading_enabled: boolean
}

export interface Session {
  date: string
  open: string
  close: string
  early_close: boolean
}

export interface SymbolResult {
  symbol: string
  fetched: number
  stored: number
  skipped_incomplete: number
  error?: string
}

export interface SyncReport {
  started_at: string
  finished_at: string
  calendar: string
  bars: SymbolResult[]
  quote_error?: string
  ok: boolean
}

export interface MarketStatus {
  provider_configured: boolean
  provider: string
  feed: string
  limitations: string[]
  symbols: string[]
  timeframe: string
  polling_enabled: boolean
  market: {
    now: string
    is_open: boolean
    calendar_known: boolean
    session?: Session
    next_open?: string
    next_close?: string
    early_close: boolean
  }
  last_sync?: SyncReport
}

export type StrategyAction = 'NONE' | 'ENTER_LONG' | 'EXIT_LONG'

export interface Check {
  name: string
  passed: boolean
  detail: string
}

export interface Evaluation {
  symbol: string
  bar_start?: string
  price: number
  action: StrategyAction
  score: number
  stop?: number
  target?: number
  indicators: Record<string, number>
  entry_checks: Check[]
  exit_checks: Check[]
  note?: string
}

export interface Signal {
  id: number
  uid: string
  strategy_id: string
  symbol: string
  timeframe: string
  bar_start: string
  generated_at: string
  action: Exclude<StrategyAction, 'NONE'>
  score: number
  price: number
  stop?: number
  target?: number
  status: string
  status_reason?: string
}

export interface SymbolScan {
  symbol: string
  evaluation?: Evaluation
  signal?: Signal
  new_signal: boolean
  skipped?: string
}

export interface ScanResult {
  ran_at: string
  live: boolean
  session_date: string
  strategy_id: string
  params_hash: string
  timeframe: string
  symbols: SymbolScan[]
  error?: string
}

export interface ModelInfo {
  name: string
  parameter_size?: string
  quantization?: string
}

export interface AIStatus {
  mode: 'off' | 'advisory' | 'gate'
  model: string
  provider: string
  min_confidence: number
  reachable: boolean
  model_installed: boolean
  installed_models: ModelInfo[]
  error?: string
  prompt_version: string
}

export interface Recommendation {
  symbol: string
  action: 'BUY' | 'SELL' | 'HOLD' | 'NO_ACTION'
  confidence: number
  reasoning: string
  risk_flags: string[]
  suggested_holding_period: string
}

export interface Analysis {
  id: number
  signal_uid?: string
  symbol: string
  model: string
  prompt_version: string
  valid: boolean
  error?: string
  recommendation?: Recommendation
  latency_ms: number
  created_at: string
}

export interface ModelStats {
  model: string
  prompt_version: string
  analyses: number
  valid_rate: number
  avg_latency_ms: number
  avg_confidence: number
  buys: number
  sells: number
  holds: number
  no_actions: number
}
