import { authed, request } from '@/services/request'
import type { LongtermConfig, LongtermView } from '@/types/longterm'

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
