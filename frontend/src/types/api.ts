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
  /** Feed used for history downloads and backtests. */
  history_feed?: string
  history_note?: string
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
  /** Context window in tokens requested from Ollama. */
  num_ctx?: number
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
  provider?: string
  /** The exact user prompt sent to the model (market data only). */
  prompt?: string
  /** The model's raw reply before validation. */
  response_raw?: string
  prompt_tokens?: number
  completion_tokens?: number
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

// --- Simulation (Phase 5). All *_cents fields are integer US cents. ---
export interface SimSession {
  id: string
  name: string
  status: 'running' | 'paused' | 'completed' | 'aborted'
  starting_capital_cents: number
  duration_days: number
  market_data_feed: string
  started_at: string
  ends_at: string
  ended_at?: string
  notes?: string
}

export interface SimAccount {
  id: string
  starting_cash_cents: number
  cash_cents: number
  realized_pnl_cents: number
  fees_cents: number
}

export interface PositionView {
  symbol: string
  qty: number
  cost_basis_cents: number
  stop_cents?: number
  target_cents?: number
  opened_at: string
  mark: number
  mark_source: 'quote' | 'bar_fallback' | 'cost'
  market_value_cents: number
  unrealized_pnl_cents: number
}

export interface Valuation {
  cash_cents: number
  positions_value_cents: number
  equity_cents: number
  unrealized_pnl_cents: number
  realized_pnl_cents: number
  positions: PositionView[]
}

export interface SimulationView {
  session: SimSession | null
  account?: SimAccount
  valuation?: Valuation
  day?: { date: string; start_equity_cents: number; halted: boolean; halt_reason?: string }
  day_pnl_cents: number
  trades_today: number
  open_orders: number
  market_open: boolean
  limits: {
    max_open_positions: number
    max_exposure_cents: number
    max_position_value_cents: number
    risk_per_trade_min_cents: number
    risk_per_trade_max_cents: number
    daily_loss_limit_cents: number
    max_trades_per_day: number
    fractional_shares?: boolean
  }
  execution: {
    slippage_bps: number
    min_slippage_cents: number
    commission_cents: number
    sell_fee_bps: number
    partial_fills: boolean
    fallback_spread_bps: number
    eod_exit_minutes: number
  }
  feed: string
}

export interface Trade {
  id: number
  symbol: string
  qty: number
  entry_price: number
  exit_price: number
  net_pnl_cents: number
  fees_cents: number
  exit_reason: string
  closed_at: string
}

export interface RiskEvent {
  id: number
  occurred_at: string
  kind: string
  symbol?: string
  blocking: boolean
  message: string
}

export interface Snapshot {
  taken_at: string
  cash_cents: number
  positions_value_cents: number
  equity_cents: number
  realized_pnl_cents: number
  unrealized_pnl_cents: number
  open_positions: number
}

export interface Order {
  id: string
  client_order_id: string
  symbol: string
  side: 'buy' | 'sell'
  type: 'market' | 'limit'
  qty: number
  filled_qty: number
  avg_fill_price_cents: number
  fees_cents: number
  status: 'accepted' | 'partially_filled' | 'filled' | 'canceled' | 'rejected'
  reject_reason?: string
  intent: 'entry' | 'exit'
  reason: string
  signal_uid?: string
  created_at: string
}

export interface Fill {
  id: number
  order_id: string
  symbol: string
  side: 'buy' | 'sell'
  qty: number
  price_cents: number
  fee_cents: number
  slippage_cents: number
  price_source: string
  filled_at: string
}

export interface Bar {
  symbol: string
  start: string
  open: number
  high: number
  low: number
  close: number
  volume: number
}

export interface BacktestRequest {
  name?: string
  symbols: string[]
  from: string // YYYY-MM-DD (exchange date)
  to: string
  starting_capital_cents?: number
  scale_limits?: boolean
}

export interface BacktestMetrics {
  starting_capital_cents: number
  final_equity_cents: number
  net_pnl_cents: number
  return_pct: number
  trades: number
  wins: number
  losses: number
  win_rate: number // 0..1
  avg_win_cents: number
  avg_loss_cents: number
  profit_factor: number
  expectancy_cents: number
  max_drawdown_cents: number
  max_drawdown_pct: number
  fees_cents: number
  signals: number
  entries_rejected: number
  rejection_reasons: Record<string, number>
  exit_reasons: Record<string, number>
  pnl_by_symbol_cents: Record<string, number>
  sessions: number
  halted_days: number
  buy_hold_return_pct?: number
  buy_hold_pnl_cents?: number
}

export interface SymbolDiag {
  bars_in_range: number
  scans: number
  evaluated: number
  entry_signals: number
  skipped: Record<string, number>
  failed_checks: Record<string, number>
  risk_blocked?: Record<string, number>
}

export interface BacktestSummary {
  id: string
  name: string
  created_at: string
  from: string
  to: string
  symbols: string[]
  params_hash: string
  metrics: BacktestMetrics
}

export interface BacktestJob {
  id: string
  status: 'preparing' | 'running' | 'done' | 'failed'
  request: BacktestRequest
  started_at: string
  finished_at?: string
  sessions_done: number
  sessions_total: number
  error?: string
  summary?: BacktestSummary
}

export interface BacktestList {
  current: BacktestJob | null
  runs: BacktestSummary[]
  default_symbols: string[]
  can_fetch: boolean
  default_capital_cents: number
}

export interface BacktestResult {
  id: string
  name: string
  created_at: string
  request: BacktestRequest
  timeframe: string
  feed: string
  strategy_id: string
  strategy_version: number
  params_hash: string
  assumptions: Record<string, string | number | boolean>
  metrics: BacktestMetrics
  trades: Trade[]
  equity: { time: string; equity_cents: number }[]
  warnings: string[]
  duration_ms: number
  fingerprint: string
  diagnostics?: Record<string, SymbolDiag>
  buy_hold?: Record<string, { first_open: number; last_close: number; return_pct: number }>
  benchmark?: { time: string; equity_cents: number }[]
}
