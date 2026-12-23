import { authed, request } from '@/services/request'
import type { MonthlyPlan, MonthlyView } from '@/types/autoinvest'

const post = (path: string, token: string, body: unknown = {}) => request<MonthlyView>(`/autoinvest/${path}`, authed('POST', token, body))

export const getMonthly = (signal?: AbortSignal) =>
  request<MonthlyView>('/autoinvest', { signal }).then((v) => {
    if (!v?.lock || !v.totals || !Array.isArray(v.requirements)) throw new Error('unexpected monthly investing response')
    return v
  })

/** Saves the plan. A higher amount or limit, or another mix, disarms. */
export const savePlan = (p: MonthlyPlan, token: string) => request<MonthlyView>('/autoinvest/plan', authed('PUT', token, p))

/** Allows real purchases. The server checks everything again. */
export const armMonthly = (phrase: string, token: string) => post('arm', token, { phrase })
export const disarmMonthly = (token: string) => post('disarm', token)

/** Makes this month's purchase right away; the server buys a month only once. */
export const buyMonth = (token: string) => post('buy', token)

/** Sells everything of one holding and pauses the plan. */
export const sellHolding = (symbol: string, token: string) => post('sell', token, { symbol })

/** Takes the account as it is after a difference. */
export const acceptAccount = (token: string) => post('accept', token)
