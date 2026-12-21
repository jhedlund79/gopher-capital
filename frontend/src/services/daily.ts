import { authed, request } from '@/services/request'
import type { DailyView } from '@/types/daily'

export const getDaily = (signal?: AbortSignal) =>
  request<DailyView>('/daily', { signal }).then((v) => {
    if (!v?.rules || !v.status) throw new Error('unexpected daily-strategy response')
    return v
  })

export const runDailyBacktest = (token: string) => request<DailyView>('/daily/backtest', authed('POST', token))

export const startDailyPaper = (rule: string, capitalCents: number, replace: boolean, token: string) =>
  request<DailyView>('/daily/paper/start', authed('POST', token, { rule, capital_cents: capitalCents, replace }))

export const stopDailyPaper = (token: string) => request<DailyView>('/daily/paper/stop', authed('POST', token))
