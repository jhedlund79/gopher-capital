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
