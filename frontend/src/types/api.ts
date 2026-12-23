// Mirrors backend/internal/api and docs/openapi.yaml.
export interface Health {
  status: 'ok' | 'degraded'
  version: string
  time: string
  database: 'ok' | 'error'
  schema_version: number
  trading_mode: 'simulation' | 'paper' | 'live'
  live_trading_enabled: boolean
  live_dry_run?: boolean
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
  indicators?: Record<string, number>
  reasons?: Check[]
  params_hash?: string
}

export interface SymbolScan {
  symbol: string
  /** Strategy this row evaluated (one row per symbol and enabled strategy). */
  strategy_id?: string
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
  /** Every strategy evaluated by the scan, in evaluation order. */
  strategies?: { id: string; params_hash: string }[]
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
  /** No planned end (production mode, D-046); ends_at is far in the future. */
  continuous?: boolean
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
  /** Bought by hand: the strategy leaves it alone. */
  manual?: boolean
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
  /** Strategy whose signal opened the position ('' / absent if unknown). */
  strategy?: string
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
  profile?: string // conservative | balanced | aggressive; omitted = current settings
  /** Strategies replayed together (empty = the enabled ones). */
  strategies?: string[]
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
  by_strategy?: PerfGroup[]
  sessions: number
  halted_days: number
  buy_hold_return_pct?: number
  buy_hold_pnl_cents?: number
  /** Only on runs that replayed stored local-AI reviews as a gate. */
  ai_gate?: { reviewed: number; vetoed: number; missing: number }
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
  strategy_id?: string
  params_hash: string
  profile?: string
  metrics: BacktestMetrics
}

export interface BacktestJob {
  id: string
  kind?: 'run' | 'compare'
  status: 'preparing' | 'running' | 'done' | 'failed' | 'cancelled'
  request: BacktestRequest
  compare?: CompareRequest
  step?: string
  steps_done?: number
  steps_total?: number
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
  comparisons?: ComparisonSummary[]
  profiles?: { id: string; name: string; summary: string }[]
}

// --- Comparisons (risk profiles side by side, walk-forward, AI gate) ---

export interface CompareRequest extends BacktestRequest {
  variants: string[] // current | conservative | balanced | aggressive | rising_stop | limit_similar
  oos_pct?: number // 0 = no split; 10..50
  folds?: number // held-out periods, 1..4
  ai_compare?: boolean
}

export interface ComparisonSegment {
  run_id: string
  from: string
  to: string
  params_hash: string
  metrics: BacktestMetrics
  equity: { time: string; equity_cents: number }[]
}

export interface ComparisonRow {
  variant: string
  label: string
  full?: ComparisonSegment
  in_sample?: ComparisonSegment
  out_of_sample?: ComparisonSegment
  /** One entry per window, in the order of Comparison.folds. */
  folds?: { in_sample: ComparisonSegment; out_of_sample: ComparisonSegment }[]
  held_out?: HeldOut
}

/** Results added up over several held-out periods. */
export interface HeldOut {
  net_pnl_cents: number
  trades: number
  periods: number
  profitable_periods: number
  without_best_cents: number
}

export interface ComparisonSplit {
  oos_pct: number
  in_from: string
  in_to: string
  out_from: string
  out_to: string
  in_sessions: number
  out_sessions: number
  selected?: string
  rule: string
}

export interface Comparison {
  id: string
  name: string
  created_at: string
  request: CompareRequest
  rows: ComparisonRow[]
  split?: ComparisonSplit
  folds?: ComparisonSplit[]
  walk_forward?: HeldOut
  ai?: {
    available: boolean
    reason: string
    stored_reviews: number
    without_ai?: ComparisonSegment
    with_ai?: ComparisonSegment
  }
  warnings: string[]
  duration_ms: number
}

export interface ComparisonSummary {
  id: string
  name: string
  created_at: string
  from: string
  to: string
  symbols: string[]
  variants: string[]
  oos_pct: number
  folds?: number
  ai_compare: boolean
  best?: string
}

// --- Risk-appetite profiles ---

export interface ProfileChange {
  section: 'risk' | 'strategy'
  key: string
  from: number | boolean
  to: number | boolean
  money?: boolean
}

export interface RiskProfile {
  id: string
  name: string
  summary: string
  highlights: string[]
  risk: RiskSettings
  params: Record<string, number | boolean>
  param_changes: Record<string, number | boolean>
  preview: ProfileChange[]
  available: boolean
  unavailable_reason?: string
}

export interface ProfilesView {
  profiles: RiskProfile[]
  match: { profile: string; risk: string; params: string }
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
  strategies?: { id: string; name: string; version: number; params_hash: string }[]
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

// --- Product features: performance, journal, activity, reports, settings ---

export interface EquityPt {
  time: string
  equity_cents: number
}

export interface PerfDay {
  date: string
  start_equity_cents: number
  end_equity_cents: number
  pnl_cents: number
  return_pct: number
  trades: number
  wins: number
  losses: number
  realized_pnl_cents: number
  fees_cents: number
  best_trade_cents: number
  worst_trade_cents: number
}

export interface PerfGroup {
  key: string
  trades: number
  wins: number
  net_pnl_cents: number
  win_rate: number
}

export interface PerfStats {
  starting_capital_cents: number
  current_equity_cents: number
  net_pnl_cents: number
  return_pct: number
  realized_pnl_cents: number
  unrealized_pnl_cents: number
  trades: number
  wins: number
  losses: number
  win_rate: number
  avg_win_cents: number
  avg_loss_cents: number
  expectancy_cents: number
  profit_factor: number
  payoff_ratio: number
  best_trade?: Trade
  worst_trade?: Trade
  max_drawdown_cents: number
  max_drawdown_pct: number
  current_drawdown_cents: number
  fees_cents: number
  slippage_cents: number
  avg_hold_minutes: number
  max_win_streak: number
  max_loss_streak: number
  trading_days: number
  positive_days: number
  negative_days: number
  daily_sharpe: number
  days: PerfDay[]
  by_symbol: PerfGroup[]
  by_exit_reason: PerfGroup[]
  by_entry_hour: PerfGroup[]
  /** Closed trades by the strategy that opened them. */
  by_strategy?: PerfGroup[]
  equity: EquityPt[]
  drawdown: EquityPt[]
  generated_at: string
}

export interface ProfitCheckItem {
  id: string
  title: string
  status: 'met' | 'not_met' | 'info'
  detail: string
}

export interface ProfitCheck {
  session_id?: string
  interim: boolean
  passed: boolean
  summary: string
  days: number
  trades: number
  starting_capital_cents: number
  net_pnl_cents: number
  data_cost_cents: number
  net_after_costs_cents: number
  benchmark: string
  benchmark_pnl_cents?: number
  break_even_monthly_pct: number
  items: ProfitCheckItem[]
}

export interface PerformanceView {
  session: SimSession
  stats: PerfStats
}

export interface RiskEventFull extends RiskEvent {
  signal_uid?: string
  details?: { checks?: { name: string; passed: boolean; blocking: boolean; detail: string }[] } & Record<string, unknown>
}

export interface Journal {
  trade: Trade & { entry_order_id: string; exit_order_id: string; opened_at: string; gross_pnl_cents: number }
  entry_order?: Order & { stop_cents?: number; target_cents?: number }
  exit_order?: Order
  fills: Fill[]
  signal?: Signal
  analysis?: Analysis
  risk_events: RiskEventFull[]
  bars: Bar[]
  hold_minutes: number
  return_pct: number
  r_multiple: number
  notes: string[]
}

export interface ActivityItem {
  id: string
  time: string
  category: string
  action: string
  symbol?: string
  summary: string
  severity: 'info' | 'warn' | 'critical'
  ref?: string
  details?: Record<string, unknown>
}

export interface DailySummary {
  session_id: string
  date: string
  day: PerfDay
  cumulative_pnl_cents: number
  trades: Trade[]
  signals: number
  ai_vetoes: number
  risk_rejections: number
  halted: boolean
  risk_events: RiskEvent[]
  headline: string
}

export interface BaselineResult {
  backtest_id: string
  net_pnl_cents: number
  return_pct: number
  trades: number
  win_rate: number
  profit_factor: number
  max_drawdown_cents: number
  note: string
}

export interface FinalReport {
  session: SimSession
  generated_at: string
  complete: boolean
  stats: PerfStats
  strategy: {
    strategies: string[] | null
    entry_signals: number
    exit_signals: number
    executed: number
    signal_outcomes: Record<string, number>
    by_strategy?: StrategyResult[]
  }
  ai: {
    models: ModelStats[] | null
    analyses: number
    invalid: number
    vetoes: number
    approved: number
    approved_trades: number
    approved_trades_wins: number
    approved_trades_pnl_cents: number
  }
  risk: { rejections: number; rejections_by_rule: Record<string, number>; halts: RiskEvent[]; halted_days: number }
  data_quality: { feed: string; fills: number; fallback_priced_fills: number; notes: string[] }
  baseline?: BaselineResult
  baseline_error?: string
  disclaimers: string[]
}

export interface RiskSettings {
  max_open_positions: number
  max_exposure_cents: number
  max_position_value_cents: number
  risk_per_trade_min_cents: number
  risk_per_trade_max_cents: number
  daily_loss_limit_cents: number
  max_trades_per_day: number
}

/** Optional trade-protection rules, off by default (D-063, D-064). R = entry price minus the first stop. */
export interface ProtectionSettings {
  rising_stop: boolean
  rising_stop_start_r: number
  rising_stop_distance_r: number
  limit_similar: boolean
  max_correlation: number
}

export interface AIRuntime {
  mode: 'off' | 'advisory' | 'gate'
  model: string
  min_confidence: number
  /** Installed models that review the same signals in shadow mode (never decide). */
  shadow_models?: string[] | null
}

export interface AlertSettings {
  desktop: boolean
  ntfy_server: string
  ntfy_topic: string
  events: string[] | null
}

export interface SettingsValues {
  symbols: string[]
  risk: RiskSettings
  ai: AIRuntime
  alerts: AlertSettings
  screener: ScreenerConfig
  protection: ProtectionSettings
}

export interface SettingsView {
  values: SettingsValues
  defaults: SettingsValues
  overridden: Record<'symbols' | 'risk' | 'ai' | 'alerts' | 'screener' | 'protection', boolean>
  bounds: { MaxExposure: number; MaxSymbols: number; MaxUniverse?: number }
  alert_events: string[]
  live_trading_enabled: boolean
  trading_mode: string
}

export interface AlertItem {
  id: number
  time: string
  kind: string
  title: string
  body: string
  priority: 'default' | 'high'
  channels: string[]
}

export interface BackupInfo {
  name: string
  size_bytes: number
  created_at: string
}

export interface StrategyResult {
  strategy: string
  entry_signals: number
  exit_signals: number
  executed: number
  trades: number
  wins: number
  win_rate: number
  net_pnl_cents: number
}

export interface StrategyInfo {
  id: string
  name: string
  description: string
  version: number
  active: boolean
  /** Signals from this strategy are generated and passed to the risk engine. */
  enabled?: boolean
  params: Record<string, number | boolean | string>
  defaults: Record<string, number | boolean | string>
  params_hash?: string
  warmup_bars?: number
  /** Why the strategy may never trade real money; absent while it is in use. */
  retired?: string
}

/** Daily screener settings (dollars are filters, not accounting values). */
export interface ScreenerConfig {
  enabled: boolean
  max_picks: number
  min_price: number
  max_price: number
  max_change_pct: number
  sources: ('most_active' | 'gainers')[] | null
  exclude: string[] | null
}

export interface ScreenerPick {
  symbol: string
  rank: number
  score: number
  price: number
  volume?: number
  trade_count?: number
  percent_change?: number
  reasons: string[]
}

export interface ScreenerResult {
  date: string
  phase: 'premarket' | 'open' | 'manual'
  ran_at: string
  data_as_of?: string
  candidates: number
  picks: ScreenerPick[]
  rejected: { symbol: string; reason: string }[]
  errors?: string[]
  config: ScreenerConfig
}

export interface ScreenerView {
  available: boolean
  config: ScreenerConfig
  last: ScreenerResult | null
  universe: { pinned: string[]; picks: string[]; positions: string[]; effective: string[] }
  next_run?: string
  running: boolean
}

// ---- Live events (GET /events/stream) ----

export type LiveEventType =
  | 'market.sync'
  | 'signal'
  | 'fill'
  | 'trade.closed'
  | 'risk'
  | 'session'
  | 'alert'
  | 'settings.changed'
  | 'ai.shadow'
  /** Synthetic: the stream (re)connected or missed events; refresh everything. */
  | 'resync'

export interface LiveEvent {
  type: LiveEventType
  id?: number
  time?: string
  data?: Record<string, unknown>
}

// ---- AI model leaderboard (GET /ai/leaderboard) ----

export interface LeaderboardOutcome {
  known: boolean
  win: boolean
  return_pct: number
  source: 'trade' | 'replay' | 'pending'
  exit?: 'stop' | 'target' | 'close'
}

export interface LeaderboardModel {
  rank: number
  model: string
  role: 'primary' | 'shadow' | 'primary+shadow'
  active: boolean
  verdicts: number
  invalid: number
  invalid_rate: number
  approvals: number
  buys: number
  holds: number
  sells: number
  no_actions: number
  avg_latency_ms: number
  p95_latency_ms: number
  agreement_n: number
  agreement_pct: number | null
  resolved: number
  correct: number
  accuracy_pct: number | null
  approved_wins: number
  approved_losses: number
  vetoed_wins: number
  vetoed_losses: number
  precision_pct: number | null
  avg_approved_return_pct: number | null
  lift_pct: number | null
  last_verdict_at?: string
}

export interface LeaderboardCell {
  action?: string
  confidence: number
  valid: boolean
  approves: boolean
  latency_ms: number
  shadow: boolean
  error?: string
}

export interface LeaderboardSignal {
  uid: string
  symbol: string
  at: string
  outcome: LeaderboardOutcome
  verdicts: Record<string, LeaderboardCell>
}

export interface Leaderboard {
  generated_at: string
  since: string
  min_confidence: number
  primary_model: string
  shadow_models: string[]
  signals: number
  resolved: number
  baseline: { resolved: number; wins: number; win_rate_pct: number | null; avg_return_pct: number | null }
  models: LeaderboardModel[]
  recent: LeaderboardSignal[]
}

/** One first-run check from GET /setup/status (booleans and short messages only). */
export interface SetupStep {
  id: 'api_token' | 'alpaca_keys' | 'market_data' | 'calendar' | 'ollama' | 'ai_model' | 'watchlist' | 'alerts' | (string & {})
  title: string
  ok: boolean
  required: boolean
  skipped?: boolean
  message: string
}

export interface SetupStatus {
  complete: boolean
  all_ok: boolean
  checked_at: string
  steps: SetupStep[]
}

// ---- Autopilot (GET /autopilot, /autopilot/history, /autopilot/candidates) ----

export type CandidateKind = 'params' | 'rules'

export interface AutopilotCandidate {
  id: string
  kind: CandidateKind
  strategy_id: string
  params?: Record<string, unknown>
  rule_spec?: unknown
  source: string
  model?: string
  /** The proposer's own explanation (untrusted text). */
  rationale?: string
  created_at: string
}

export interface AutopilotSegment {
  from: string
  to: string
  sessions: number
  trades: number
  net_pnl_cents: number
  return_pct: number
  win_rate: number
  profit_factor: number
  max_drawdown_cents: number
  max_drawdown_pct: number
  starting_capital_cents: number
}

export interface AutopilotPair {
  in_sample?: AutopilotSegment
  out_of_sample?: AutopilotSegment
}

export interface AutopilotSplit {
  symbols: string[]
  in_from: string
  in_to: string
  out_from: string
  out_to: string
  in_sessions: number
  out_sessions: number
}

export interface AutopilotLive {
  sessions: number
  trades: number
  net_pnl_cents: number
  max_drawdown_cents: number
}

export interface AutopilotEvidence {
  split?: AutopilotSplit
  baseline: AutopilotPair
  candidate: AutopilotPair
  live?: AutopilotLive
  expected_per_session_cents: number
  prior_per_session_cents: number
}

export interface AutopilotParamDiff {
  key: string
  from: unknown
  to: unknown
}

export type AutopilotAction = 'promote' | 'rollback' | 'revert' | 'reject'
export type AutopilotChangeStatus = 'monitoring' | 'confirmed' | 'rolled_back' | 'reverted' | 'superseded' | 'rejected' | 'done' | 'proposed' | 'dismissed' | 'expired'

export interface AutopilotChange {
  id: number
  created_at: string
  updated_at: string
  action: AutopilotAction
  status: AutopilotChangeStatus
  run_id?: string
  related_id?: number
  source: string
  kind: CandidateKind
  strategy_id: string
  candidate: AutopilotCandidate
  before: Record<string, unknown> | null
  after: Record<string, unknown> | null
  diff: AutopilotParamDiff[]
  evidence: AutopilotEvidence
  reasons: string[]
  explanation: string
  /** '' (absent) = template text, otherwise the local model that wrote it. */
  explanation_model?: string
}

export type AutopilotScoredStatus =
  | 'rejected'
  | 'failed'
  | 'screened_out'
  | 'failed_guardrails'
  | 'eligible'
  | 'promoted'
  | 'not_applied'

export interface AutopilotScored {
  candidate: AutopilotCandidate
  diff: AutopilotParamDiff[]
  result: AutopilotPair
  status: AutopilotScoredStatus
  reasons: string[]
  rank?: number
}

export interface AutopilotRun {
  id: string
  trigger: 'nightly' | 'weekly' | 'manual'
  started_at: string
  finished_at?: string
  status: 'running' | 'done' | 'failed' | 'skipped' | 'cancelled'
  error?: string
  outcome: string
  split?: AutopilotSplit
  baseline: AutopilotPair
  candidates: AutopilotScored[] | null
  sources: Record<string, string>
  change_id?: number
  duration_ms: number
}

export interface AutopilotSettings {
  enabled: boolean
  paused: boolean
  paused_reason?: string
  nightly: boolean
  weekly: boolean
  use_ai: boolean
  nightly_candidates: number
  weekly_candidates: number
  oos_pct: number
  min_trades: number
  margin_pct: number
  margin_cents: number
  max_drawdown_worsen_pct: number
  max_step_pct: number
  cooldown_hours: number
  monitor_sessions: number
  rollback_drawdown_mult: number
  /** Winners become proposals a person approves (always on with real money, D-047). */
  require_approval: boolean
  /** Each parameter stays within this % of its range from its anchor. */
  max_drift_pct: number
  /** Out-of-sample replays one holdout allows before it must roll forward. */
  holdout_budget: number
  /** Holdout blocks; a winner may trail the current settings in at most one. */
  consistency_blocks: number
}

export interface AutopilotBound {
  min: number
  max: number
  int?: boolean
}

export interface AutopilotStatus {
  settings: AutopilotSettings
  running?: AutopilotRun
  step?: string
  next_run?: string
  next_run_kind?: 'nightly' | 'weekly'
  last_run?: AutopilotRun
  monitoring?: AutopilotChange
  /** Newest automatic promotion or rollback in the last 72 hours. */
  recent?: AutopilotChange
  sources: string[]
  never_tuned: string[]
  bounds: Record<string, Record<string, AutopilotBound>>
  counts: Partial<Record<AutopilotAction, number>>
  /** Winner waiting for approval (approval mode). */
  proposed?: AutopilotChange
  approval_required: boolean
  holdout?: { out_from: string; out_sessions: number; peeks: number }
  /** Parameters each strategy may drift from (max_drift_pct). */
  anchors: Record<string, Record<string, unknown>> | null
}

export interface AutopilotCandidates {
  run: AutopilotRun | null
  running: boolean
  step?: string
}


// ---- AI strategy lab (GET /lab) ----

/** Declarative rule spec (backend internal/rules). Data only; shown as JSON. */
export interface RuleSpec {
  version: number
  name: string
  description?: string
  [key: string]: unknown
}

export type RuleStatus = 'candidate' | 'active' | 'retired' | 'rejected'

export interface LabMetrics {
  trades: number
  wins: number
  losses: number
  win_rate: number
  profit_factor: number
  net_pnl_cents: number
  return_pct: number
  expectancy_cents: number
  max_drawdown_cents: number
  max_drawdown_pct: number
  fees_cents: number
  signals: number
  entries_rejected: number
  buy_hold_return_pct: number
}

export interface LabSegment {
  run_id: string
  from: string
  to: string
  sessions: number
  metrics: LabMetrics
  /** null in the GET /lab list; present in GET /lab/strategies/{id}. */
  equity: { time: string; equity_cents: number }[] | null
}

export interface LabEvaluation {
  strategy_id: string
  spec_hash: string
  symbols: string[]
  from: string
  to: string
  feed: string
  oos_pct: number
  in_sample: LabSegment
  out_of_sample: LabSegment
  score: number
  passed: boolean
  reasons: string[]
  score_rule: string
  warnings: string[]
  evaluated_at: string
  duration_ms: number
}

export interface RuleStrategy {
  id: string
  spec_hash: string
  name: string
  spec: RuleSpec
  /** The spec in plain English. */
  rules: string[]
  status: RuleStatus
  status_reason?: string
  source: string
  model?: string
  /** The proposer's explanation (untrusted text, render as text only). */
  rationale?: string
  lab_run_id?: string
  score: number | null
  evaluation?: LabEvaluation
  evaluated_at?: string
  created_at: string
  updated_at: string
  enabled: boolean
}

export interface LabAttempt {
  n: number
  model: string
  system: string
  prompt: string
  response: string
  valid: number
  errors: string[]
  latency_ms: number
  prompt_tokens: number
  completion_tokens: number
}

export interface LabRunCandidate {
  strategy_id: string
  name: string
  source: string
  outcome: 'evaluated' | 'duplicate' | 'failed' | 'skipped'
  status?: RuleStatus
  score?: number
  passed: boolean
  error?: string
}

export interface LabRun {
  id: string
  trigger: string
  status: 'running' | 'done' | 'failed' | 'cancelled'
  started_at: string
  finished_at?: string
  use_ai: boolean
  model?: string
  max: number
  candidates: LabRunCandidate[]
  /** Only in GET /lab/runs/{id}. */
  attempts?: LabAttempt[]
  notes: string[]
  error?: string
  step?: string
  steps_done: number
  steps_total: number
}

export interface LabGates {
  min_trades: number
  min_oos_trades: number
  min_oos_profit_factor: number
  max_oos_drawdown_pct: number
  require_is_profit: boolean
  require_oos_profit: boolean
}

export interface LabPlan {
  symbols: string[]
  from: string
  to: string
  in_from: string
  in_to: string
  out_from: string
  out_to: string
  in_sessions: number
  out_sessions: number
}

export interface LabOverview {
  current: LabRun | null
  strategies: RuleStrategy[]
  runs: LabRun[]
  ai_ready: boolean
  model: string
  gates: LabGates
  score_rule: string
  oos_pct: number
  plan: LabPlan | null
  plan_error: string
  features: string[]
}
