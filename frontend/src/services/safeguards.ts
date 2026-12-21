import type { Calibration, KillSwitch, OpsView, Readiness, ReconcileState, SafeguardConfig, SafeguardsView, StopsView } from '@/types/safeguards'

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

export const getSafeguards = (signal?: AbortSignal) =>
  request<SafeguardsView>('/safeguards', { signal }).then((v) => {
    if (!v?.kill_switch || !v.reconciliation || !v.config) throw new Error('unexpected safeguards response')
    return v
  })

export const getReadiness = (signal?: AbortSignal) =>
  request<Readiness>('/safeguards/readiness', { signal }).then((v) => {
    if (!Array.isArray(v?.items)) throw new Error('unexpected readiness response')
    return v
  })

export const setKillSwitch = (engaged: boolean, token: string, opts: { reason?: string; flatten?: boolean } = {}) =>
  request<KillSwitch>('/safeguards/kill-switch', authed('POST', token, { engaged, source: 'dashboard', ...opts }))

export const saveSafeguardConfig = (c: SafeguardConfig, token: string) =>
  request<SafeguardsView>('/safeguards/settings', authed('PUT', token, c))

export const reconcileNow = (token: string) => request<ReconcileState>('/safeguards/reconcile', authed('POST', token))

export const clearReconcileHalt = (token: string) => request<ReconcileState>('/safeguards/reconcile/clear', authed('POST', token))

export const getOps = (signal?: AbortSignal) =>
  request<OpsView>('/ops', { signal }).then((v) => {
    if (typeof v?.healthy !== 'boolean') throw new Error('unexpected ops response')
    return v
  })

export const getCalibration = (signal?: AbortSignal) =>
  request<Calibration>('/calibration', { signal }).then((v) => {
    if (!v?.status || !v.all) throw new Error('unexpected calibration response')
    return v
  })

export const getStops = (signal?: AbortSignal) =>
  request<StopsView>('/broker/stops', { signal }).then((v) => {
    if (!Array.isArray(v?.active)) throw new Error('unexpected stops response')
    return v
  })
