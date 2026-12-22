import { authed, request } from '@/services/request'
import type { RsuPlan, RsuVest, RsuView } from '@/types/rsu'

export type VestInput = Pick<RsuVest, 'date' | 'grant' | 'shares' | 'price'> & { withheld: number | null }

export const getRsu = (signal?: AbortSignal) =>
  request<RsuView>('/rsu', { signal }).then((v) => {
    if (!v?.settings || !v.lots) throw new Error('unexpected company stock response')
    return v
  })

export const saveRsuSettings = (symbol: string, otherSavingsCents: number | null, token: string) =>
  request<RsuView>('/rsu/settings', authed('PUT', token, { symbol, other_savings_cents: otherSavingsCents }))

export const saveVest = (id: number | null, v: VestInput, token: string) =>
  request<RsuView>(id === null ? '/rsu/vests' : `/rsu/vests/${id}`, authed(id === null ? 'POST' : 'PUT', token, v))

export const deleteVest = (id: number, token: string) => request<RsuView>(`/rsu/vests/${id}`, authed('DELETE', token))

export const addSale = (s: { vest_id: number; date: string; shares: number; proceeds_cents: number }, token: string) =>
  request<RsuView>('/rsu/sales', authed('POST', token, s))

export const deleteSale = (id: number, token: string) => request<RsuView>(`/rsu/sales/${id}`, authed('DELETE', token))

/** Sends the file to the backend on this computer; apply=false only previews. */
export const importRsu = (content: string, apply: boolean, token: string) =>
  request<RsuPlan>('/rsu/import', authed('POST', token, { content, apply }))

/** Reads a chosen file as base64. */
export function fileBase64(f: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader()
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ''))
    r.onerror = () => reject(new Error('the file could not be read'))
    r.readAsDataURL(f)
  })
}
