import type {
  AIStatus,
  Analysis,
  BacktestJob,
  BacktestList,
  BacktestRequest,
  BacktestResult,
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

/** Sends a simulation control request. The API token is required. */
export async function controlSimulation(action: SimAction, token: string, reason = 'dashboard'): Promise<void> {
  const res = await fetch(`${BASE}/simulation/${action}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(action === 'start' ? { name: reason } : { reason }),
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
