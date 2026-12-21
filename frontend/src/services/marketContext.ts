import type { MarketContext, NewsConfig, NewsList, RegimeConfig, SymbolNews } from '@/types/marketContext'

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

const authed = (method: 'PUT' | 'POST', token: string, body: unknown): RequestInit => ({
  method,
  headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

/** Rejects a body that is not the expected shape (e.g. an older backend). */
function shaped<T>(ok: (v: T) => boolean, what: string) {
  return (v: T) => {
    if (!v || !ok(v)) throw new Error(`unexpected ${what} response`)
    return v
  }
}

export const getMarketContext = (signal?: AbortSignal) =>
  request<MarketContext>('/market-context', { signal }).then(shaped<MarketContext>((v) => !!v.regime?.readings && !!v.regime_config, 'market context'))

export const saveMarketContextSettings = (patch: { regime?: RegimeConfig; news?: NewsConfig }, token: string) =>
  request<MarketContext>('/market-context/settings', authed('PUT', token, patch))

/** Cached headlines and flags for the universe (or the given symbols). */
export const getNews = (signal?: AbortSignal, symbols?: string[], limit = 5) => {
  const q = new URLSearchParams({ limit: String(limit) })
  if (symbols?.length) q.set('symbols', symbols.join(','))
  return request<NewsList>(`/news?${q}`, { signal }).then(shaped<NewsList>((v) => Array.isArray(v.symbols) && !!v.config, 'news'))
}

export const getSymbolNews = (symbol: string, signal?: AbortSignal, limit = 20) =>
  request<SymbolNews>(`/news/${encodeURIComponent(symbol)}?limit=${limit}`, { signal }).then(
    shaped<SymbolNews>((v) => Array.isArray(v.articles) && !!v.flags, 'news'),
  )

export const refreshNews = (token: string, symbols?: string[]) =>
  request<{ requested: string[]; fetched: number; errors: string[] }>('/news/refresh', authed('POST', token, { symbols: symbols ?? [] }))
