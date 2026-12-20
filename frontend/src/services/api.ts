import type { Health } from '../types/api'

const BASE = '/api/v1'

export async function getHealth(signal?: AbortSignal): Promise<Health> {
  const res = await fetch(`${BASE}/health`, { signal })
  // 503 still carries a Health body describing what is degraded.
  if (!res.ok && res.status !== 503) {
    throw new Error(`health request failed: HTTP ${res.status}`)
  }
  return (await res.json()) as Health
}
