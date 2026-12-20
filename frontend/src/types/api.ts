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
