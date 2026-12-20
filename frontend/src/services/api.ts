import type {
  AIStatus,
  Analysis,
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

export const getTrades = (signal?: AbortSignal) => getJSON<{ trades: Trade[] }>('/trades?limit=8', signal)

export const getRiskEvents = (signal?: AbortSignal) => getJSON<{ events: RiskEvent[] }>('/risk/events?limit=8', signal)
