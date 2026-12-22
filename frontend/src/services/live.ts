import { authed, request as send } from '@/services/request'
import type { LiveLimits, LiveOrder, LiveState, LiveView } from '@/types/live'

const BASE = '/api/v1'

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${BASE}${path}`, init)
  if (!res.ok) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* body was not JSON */
    }
    throw new Error(detail || `${path} failed: HTTP ${res.status}`)
  }
  return (await res.json()) as T
}

const post = (token: string, body: unknown): RequestInit => ({
  method: 'POST',
  headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export const getLive = (signal?: AbortSignal) =>
  request<LiveView>('/live', { signal }).then((v) => {
    if (typeof v?.active !== 'boolean' || !v.state || !v.limits || !Array.isArray(v.blockers)) throw new Error('unexpected live response')
    return v
  })

/** Arms real-money entries. The server re-checks everything; the phrase must match exactly. */
export const armLive = (phrase: string, token: string) => request<LiveState>('/live/arm', post(token, { phrase, source: 'api' }))

export const disarmLive = (token: string, reason = 'disarmed from the dashboard') =>
  request<LiveState>('/live/disarm', post(token, { reason, source: 'api' }))

/** Changes the real-money limits. Raising one disarms. */
export const saveLiveLimits = (l: LiveLimits, token: string) => send<LiveView>('/live/limits', authed('PUT', token, l))

/** Buys with real money (or logs it in dry run). The same id never buys twice. */
export const buyLive = (o: { request_id: string; symbol: string; amount_cents: number }, token: string) => send<LiveOrder>('/live/buy', authed('POST', token, o))

/** Sells everything of a stock that was bought by hand. */
export const sellLive = (symbol: string, token: string) => send<LiveOrder>('/live/sell', authed('POST', token, { symbol }))
