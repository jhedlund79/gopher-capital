import { useEffect, useState } from 'react'

/** sessionStorage key for a token typed by hand (kept only in this tab). */
export const TOKEN_KEY = 'gopher-capital.apiToken'

export type TokenState =
  | { kind: 'loading' }
  | { kind: 'auto'; token: string } // provided by the local backend
  | { kind: 'missing' } // API_TOKEN is empty in .env
  | { kind: 'manual'; token: string; reason: string } // automatic sign-in unavailable: type it

let cached: Promise<TokenState> | undefined

async function fetchLocalToken(): Promise<TokenState> {
  const manual = (reason: string): TokenState => ({ kind: 'manual', token: sessionStorage.getItem(TOKEN_KEY) ?? '', reason })
  try {
    // The second header is the old name: after `make rollback` this dashboard talks to a server that only knows that one.
    const res = await fetch('/api/v1/auth/local-token', { headers: { 'X-Gopher-Capital-Dashboard': '1', 'X-MicroTrader-Dashboard': '1' } })
    const body = (await res.json()) as { token?: string; configured?: boolean; error?: string }
    if (!res.ok) return manual(body.error ?? `HTTP ${res.status}`)
    return body.configured && body.token ? { kind: 'auto', token: body.token } : { kind: 'missing' }
  } catch (e) {
    return manual(e instanceof Error ? e.message : String(e))
  }
}

/** The API token for state-changing calls. On this computer the backend
 * provides it automatically, so nothing has to be typed. */
export function useApiToken(): [TokenState, (token: string) => void] {
  const [state, setState] = useState<TokenState>({ kind: 'loading' })
  useEffect(() => {
    let live = true
    cached ??= fetchLocalToken()
    void cached.then((s) => {
      if (!s || s.kind === 'missing') cached = undefined // retry after .env is fixed
      if (live) setState(s)
    })
    return () => {
      live = false
    }
  }, [])
  const setManual = (token: string) =>
    setState((s) => (s.kind === 'manual' ? { ...s, token } : s))
  return [state, setManual]
}

/** The token to send, or '' if none is available yet. */
export const tokenOf = (s: TokenState) => (s.kind === 'auto' || s.kind === 'manual' ? s.token : '')

/** Remembers a typed token for this tab once it has worked, and asks the
 * server for the session cookie that reads need when API_READ_AUTH is on. */
export function rememberManualToken(s: TokenState) {
  if (s.kind !== 'manual' || !s.token) return
  const first = sessionStorage.getItem(TOKEN_KEY) !== s.token
  sessionStorage.setItem(TOKEN_KEY, s.token)
  cached = Promise.resolve(s) // for the forms opened from now on
  if (first) {
    void fetch('/api/v1/auth/session', { method: 'POST', headers: { Authorization: `Bearer ${s.token}` } }).catch(() => undefined)
  }
}

/** Fetches the local token once before the app renders, so the session
 * cookie (API_READ_AUTH) is in place before the first data request. */
export function primeSession(): Promise<unknown> {
  cached ??= fetchLocalToken()
  return cached
}

/** For tests. */
export function resetTokenCache() {
  cached = undefined
}
