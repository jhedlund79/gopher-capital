import type { LongtermConfig, LongtermView } from '@/types/longterm'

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

const authed = (method: 'PUT' | 'POST', token: string, body?: unknown): RequestInit => ({
  method,
  headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
  body: body === undefined ? undefined : JSON.stringify(body),
})

export const getLongterm = (signal?: AbortSignal) =>
  request<LongtermView>('/longterm', { signal }).then((v) => {
    if (!v?.config || !v.status) throw new Error('unexpected long-term response')
    return v
  })

export const refreshLongterm = (token: string) => request<LongtermView>('/longterm/refresh', authed('POST', token))

export const backtestLongterm = (years: number, token: string) => request<LongtermView>('/longterm/backtest', authed('POST', token, { years }))

export const saveLongtermConfig = (c: LongtermConfig, token: string) => request<LongtermView>('/longterm/config', authed('PUT', token, c))

export const startLongtermPortfolio = (capitalCents: number, replace: boolean, token: string) =>
  request<LongtermView>('/longterm/portfolio/start', authed('POST', token, { capital_cents: capitalCents, replace }))

export const stopLongtermPortfolio = (token: string) => request<LongtermView>('/longterm/portfolio/stop', authed('POST', token))
