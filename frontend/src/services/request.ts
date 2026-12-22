const BASE = '/api/v1'

/** The server answered and refused. */
export class HttpError extends Error {
  readonly status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

/** Runs one purchase under an id the server never carries out twice. A refusal
 * (4xx) starts a new id; without an answer it stays, so a retry is safe. */
export function once(): <T>(send: (id: string) => Promise<T>) => Promise<T> {
  let id = crypto.randomUUID()
  return async (send) => {
    try {
      return await send(id)
    } catch (e) {
      if (e instanceof HttpError && e.status < 500) id = crypto.randomUUID()
      throw e
    }
  }
}

/** JSON request; errors carry the server's message. */
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${BASE}${path}`, init)
  if (!res.ok) {
    let detail = ''
    try {
      detail = ((await res.json()) as { error?: string }).error ?? ''
    } catch {
      /* body was not JSON */
    }
    throw new HttpError(detail || `${path} failed: HTTP ${res.status}`, res.status)
  }
  return (await res.json()) as T
}

export const authed = (method: 'PUT' | 'POST' | 'DELETE', token: string, body?: unknown): RequestInit => ({
  method,
  headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
  body: body === undefined ? undefined : JSON.stringify(body),
})
