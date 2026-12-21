import type { LiveState, LiveView } from '@/types/live'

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
    if (typeof v?.active !== 'boolean' || !v.state || !Array.isArray(v.blockers)) throw new Error('unexpected live response')
    return v
  })

/** Arms real-money entries. The server re-checks everything; the phrase must match exactly. */
export const armLive = (phrase: string, token: string) => request<LiveState>('/live/arm', post(token, { phrase, source: 'api' }))

export const disarmLive = (token: string, reason = 'disarmed from the dashboard') =>
  request<LiveState>('/live/disarm', post(token, { reason, source: 'api' }))
