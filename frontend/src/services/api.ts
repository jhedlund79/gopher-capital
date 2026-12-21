import type {
  ActivityItem,
  AlertItem,
  BackupInfo,
  DailySummary,
  FinalReport,
  Journal,
  PerformanceView,
  ProfitCheck,
  SettingsValues,
  SettingsView,
  SimSession,
  StrategyInfo,
  AIStatus,
  Analysis,
  BacktestJob,
  Leaderboard,
  BacktestList,
  BacktestRequest,
  BacktestResult,
  Comparison,
  CompareRequest,
  ProfilesView,
  Bar,
  Fill,
  Order,
  Snapshot,
  Health,
  MarketStatus,
  ModelStats,
  RiskEvent,
  ScanResult,
  Signal,
  SimulationView,
  Trade,
  ScreenerResult,
  ScreenerView,
  SetupStatus,
  SyncReport,
  AutopilotStatus,
  AutopilotChange,
  AutopilotCandidates,
  AutopilotSettings,
  LabOverview,
  LabRun,
  RuleStrategy,
} from '@/types/api'

const BASE = '/api/v1'

async function getJSON<T>(path: string, signal?: AbortSignal, okStatuses: number[] = []): Promise<T> {
  const res = await fetch(`${BASE}${path}`, { signal })
  if (!res.ok && !okStatuses.includes(res.status)) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* body was not JSON */
    }
    throw new Error(`${path} failed: HTTP ${res.status}${detail ? ` – ${detail}` : ''}`)
  }
  return (await res.json()) as T
}

// 503 still carries a Health body describing what is degraded.
export const getHealth = (signal?: AbortSignal) => getJSON<Health>('/health', signal, [503])

export const getMarketStatus = (signal?: AbortSignal) => getJSON<MarketStatus>('/market/status', signal)

export const getLastScan = (signal?: AbortSignal) => getJSON<{ scan: ScanResult | null }>('/scanner', signal)

export const getSignals = (signal?: AbortSignal) =>
  getJSON<{ signals: Signal[] }>('/signals?limit=10', signal)

export const getAIStatus = (signal?: AbortSignal) => getJSON<AIStatus>('/ai/status', signal)

export const getAnalyses = (signal?: AbortSignal) => getJSON<{ analyses: Analysis[] }>('/ai/analyses?limit=8', signal)

export const getModelStats = (signal?: AbortSignal) => getJSON<{ models: ModelStats[] }>('/ai/models/stats', signal)

export const getLeaderboard = (days: number, signal?: AbortSignal) => getJSON<Leaderboard>(`/ai/leaderboard?days=${days}`, signal)

/** URL of the live event stream (server-sent events). */
export const EVENTS_URL = `${BASE}/events/stream`

export const getSimulation = (signal?: AbortSignal) => getJSON<SimulationView>('/simulation', signal)

export const getTrades = (signal?: AbortSignal, limit = 8) =>
  getJSON<{ trades: Trade[]; fills: Fill[] }>(`/trades?limit=${limit}`, signal)

export const getOrders = (signal?: AbortSignal, limit = 100) => getJSON<{ orders: Order[] }>(`/orders?limit=${limit}`, signal)

export const getPortfolio = (signal?: AbortSignal) =>
  getJSON<{ snapshots: Snapshot[]; day_pnl_cents: number }>('/portfolio', signal)

export const getBars = (symbol: string, signal?: AbortSignal) =>
  getJSON<{ bars: Bar[] }>(`/market/bars?symbol=${encodeURIComponent(symbol)}`, signal)

export const getSymbolSignals = (symbol: string, signal?: AbortSignal) =>
  getJSON<{ signals: Signal[] }>(`/signals?symbol=${encodeURIComponent(symbol)}&limit=200`, signal)

export type SimAction = 'start' | 'pause' | 'resume' | 'emergency-stop' | 'stop'

async function postJSON<T>(path: string, token: string, body: unknown): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* not JSON */
    }
    throw new Error(detail || `HTTP ${res.status}`)
  }
  return (await res.json()) as T
}

export const getBacktests = (signal?: AbortSignal) => getJSON<BacktestList>('/backtests', signal)

export const getBacktest = (id: string, signal?: AbortSignal) =>
  getJSON<BacktestResult>(`/backtests/${encodeURIComponent(id)}`, signal)

/** Starts a background backtest. The API token is required. */
export const startBacktest = (req: BacktestRequest & { fetch: boolean }, token: string) =>
  postJSON<BacktestJob>('/backtests', token, req)

/** Starts a background comparison (profiles side by side, walk-forward, AI gate). The API token is required. */
export const startComparison = (req: CompareRequest & { fetch: boolean }, token: string) =>
  postJSON<BacktestJob>('/backtests/compare', token, req)

export const getComparison = (id: string, signal?: AbortSignal) =>
  getJSON<Comparison>(`/backtests/comparisons/${encodeURIComponent(id)}`, signal)

/** Cancels the running backtest or comparison. The API token is required. */
export const cancelBacktest = (token: string) => postJSON<{ current: BacktestJob | null }>('/backtests/cancel', token, {})

export const getProfiles = (signal?: AbortSignal) => getJSON<ProfilesView>('/profiles', signal)

/** Applies a risk profile (risk limits + strategy parameters). The API token is required. */
export const applyProfile = (id: string, token: string) =>
  postJSON<ProfilesView>(`/profiles/${encodeURIComponent(id)}/apply`, token, {})

/** Sends a simulation control request. The API token is required. */
export async function controlSimulation(action: SimAction, token: string, reason = 'dashboard', opts: { continuous?: boolean } = {}): Promise<void> {
  const res = await fetch(`${BASE}/simulation/${action}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(action === 'start' ? { name: reason, ...(opts.continuous ? { continuous: true } : {}) } : { reason }),
  })
  if (!res.ok) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* not JSON */
    }
    throw new Error(detail || `HTTP ${res.status}`)
  }
}

export const getRiskEvents = (signal?: AbortSignal) => getJSON<{ events: RiskEvent[] }>('/risk/events?limit=8', signal)

// --- Product features ---

const q = (params: Record<string, string | number | undefined>) => {
  const u = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== '') u.set(k, String(v))
  const s = u.toString()
  return s ? `?${s}` : ''
}

export const getSessions = (signal?: AbortSignal) => getJSON<{ sessions: SimSession[] }>('/sessions', signal)

export const getProfitCheck = (signal?: AbortSignal) => getJSON<ProfitCheck>('/performance/profit-check', signal)

export const getPerformance = (session?: string, signal?: AbortSignal) =>
  getJSON<PerformanceView>(`/performance${q({ session })}`, signal)

export const getJournal = (tradeId: number, signal?: AbortSignal) => getJSON<Journal>(`/trades/${tradeId}/journal`, signal)

export const getAllTrades = (signal?: AbortSignal) => getJSON<{ trades: Trade[]; fills: Fill[] }>('/trades?limit=1000', signal)

export interface ActivityQuery {
  category?: string
  q?: string
  symbol?: string
  before?: string
  limit?: number
}

export const getActivity = (f: ActivityQuery, signal?: AbortSignal) =>
  getJSON<{ items: ActivityItem[] }>(`/activity${q({ ...f })}`, signal)

export const getDailyReports = (session?: string, signal?: AbortSignal) =>
  getJSON<{ session: SimSession; days: DailySummary[] }>(`/reports/daily${q({ session })}`, signal)

export const getFinalReport = (session?: string, signal?: AbortSignal) =>
  getJSON<{ stored: boolean; stored_at?: string; report: FinalReport }>(`/reports/final${q({ session })}`, signal)

export const generateFinalReport = (session: string, token: string) =>
  postJSON<{ status: string }>(`/reports/final${q({ session })}`, token, {})

export const exportUrl = (what: 'trades.csv' | 'daily.csv' | 'activity.csv', session?: string) =>
  `${BASE}/export/${what}${q({ session })}`

export const getSettings = (signal?: AbortSignal) => getJSON<SettingsView>('/settings', signal)

async function sendJSON<T>(method: 'PUT' | 'POST', path: string, token: string, body: unknown): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* not JSON */
    }
    throw new Error(detail || `HTTP ${res.status}`)
  }
  return (await res.json()) as T
}

export const saveSettings = (patch: Partial<SettingsValues>, token: string) => sendJSON<SettingsView>('PUT', '/settings', token, patch)

export const resetSettings = (sections: string[], token: string) =>
  sendJSON<SettingsView>('POST', '/settings/reset', token, { sections })

export const getStrategies = (signal?: AbortSignal) => getJSON<{ strategies: StrategyInfo[] }>('/strategies', signal)

export const saveStrategyParams = (id: string, params: Record<string, unknown>, token: string) =>
  sendJSON<unknown>('PUT', `/strategies/${encodeURIComponent(id)}/params`, token, params)

export const setStrategyEnabled = (id: string, enabled: boolean, token: string) =>
  sendJSON<StrategyInfo>('PUT', `/strategies/${encodeURIComponent(id)}/enabled`, token, { enabled })

export const getAlerts = (after = 0, signal?: AbortSignal) => getJSON<{ alerts: AlertItem[] }>(`/alerts${q({ after })}`, signal)

export const sendTestAlert = (token: string) => postJSON<{ alerts: AlertItem[] }>('/alerts/test', token, {})

export const getBackups = (signal?: AbortSignal) => getJSON<{ backups: BackupInfo[] }>('/backups', signal)

export const getScreener = (signal?: AbortSignal) => getJSON<ScreenerView>('/screener', signal)

export const runScreener = (token: string) => postJSON<{ result: ScreenerResult; screener: ScreenerView }>('/screener/run', token, {})

export interface BackupDrill {
  file: string
  ok: boolean
  integrity: string
  schema_version: number
  sessions: number
  orders: number
  fills: number
  detail?: string
  checked_at: string
}

/** Restore drill on the newest backup (offsite copy when configured). */
export const runBackupDrill = (token: string) => postJSON<BackupDrill>('/backups/drill', token, {})

export const runBackup = (token: string) => postJSON<{ backup: BackupInfo }>('/backups', token, {})

// --- First-run setup ---

export const getSetupStatus = (signal?: AbortSignal) => getJSON<SetupStatus>('/setup/status', signal)

/** Syncs calendar, bars and quotes for the watchlist (POST /market/sync). */
export const syncMarketData = (token: string) => postJSON<SyncReport>('/market/sync', token, {})

// --- Autopilot (automatic strategy tuning with guardrails) ---

export const getAutopilot = (signal?: AbortSignal) => getJSON<AutopilotStatus>('/autopilot', signal)

export const getAutopilotHistory = (signal?: AbortSignal, limit = 100) =>
  getJSON<{ changes: AutopilotChange[] }>(`/autopilot/history${q({ limit })}`, signal)

export const getAutopilotCandidates = (signal?: AbortSignal) => getJSON<AutopilotCandidates>('/autopilot/candidates', signal)

/** Starts an autopilot run now. The API token is required. */
export const runAutopilot = (token: string) => postJSON<{ run_id: string }>('/autopilot/run', token, {})

/** Cancels the autopilot run in progress. The API token is required. */
export const cancelAutopilot = (token: string) => postJSON<{ cancelled: boolean }>('/autopilot/cancel', token, {})

/** Undoes an automatic promotion. The API token is required (audited). */
/** Approves the pending proposal (approval mode). */
export const approveAutopilotChange = (id: number, token: string) => postJSON<AutopilotChange>(`/autopilot/approve/${id}`, token, {})

/** Dismisses the pending proposal. */
export const dismissAutopilotChange = (id: number, token: string) => postJSON<AutopilotChange>(`/autopilot/dismiss/${id}`, token, {})

/** Accepts the current parameters as the new drift anchors. */
export const reanchorAutopilot = (token: string) => postJSON<unknown>('/autopilot/reanchor', token, {})

export const revertAutopilotChange = (id: number, token: string) => postJSON<AutopilotChange>(`/autopilot/revert/${id}`, token, {})

export const saveAutopilotSettings = (patch: Partial<AutopilotSettings>, token: string) =>
  sendJSON<AutopilotSettings>('PUT', '/autopilot/settings', token, patch)
// ---- AI strategy lab ----

export const getLab = (signal?: AbortSignal) => getJSON<LabOverview>('/lab', signal)

export const getRuleStrategy = (id: string, signal?: AbortSignal) =>
  getJSON<RuleStrategy>(`/lab/strategies/${encodeURIComponent(id)}`, signal)

export const getLabRun = (id: string, signal?: AbortSignal) => getJSON<LabRun>(`/lab/runs/${encodeURIComponent(id)}`, signal)

/** Starts a lab run: local AI proposals (unless noAI) plus unstored seeds, each evaluated on the full stored history. */
export const startLabRun = (opts: { max?: number; no_ai?: boolean }, token: string) => postJSON<LabRun>('/lab/run', token, opts)

export const cancelLabRun = (token: string) => postJSON<{ cancelling: boolean }>('/lab/cancel', token, {})

/** Activates a rule strategy that passed its gates (the risk engine still decides every entry). */
export const activateRuleStrategy = (id: string, token: string, reason = '') =>
  postJSON<RuleStrategy>(`/lab/strategies/${encodeURIComponent(id)}/activate`, token, { reason })

export const retireRuleStrategy = (id: string, token: string, reason = '') =>
  postJSON<RuleStrategy>(`/lab/strategies/${encodeURIComponent(id)}/retire`, token, { reason })
