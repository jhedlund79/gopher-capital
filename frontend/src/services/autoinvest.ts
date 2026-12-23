import { authed, request } from '@/services/request'
import type { MonthlyPlan, MonthlyView } from '@/types/autoinvest'

const post = (path: string, token: string, body: unknown = {}) => request<MonthlyView>(`/autoinvest/${path}`, authed('POST', token, body))

export const getMonthly = (signal?: AbortSignal) =>
  request<MonthlyView>('/autoinvest', { signal }).then((v) => {
    if (!v?.lock || !v.totals || !Array.isArray(v.plans) || !Array.isArray(v.requirements)) throw new Error('unexpected monthly investing response')
    return v
  })

/** Saves one plan (a new one when its id is 0) and the total limit of all plans.
 * A new plan, a higher amount or limit, or another mix disarms. */
export const savePlan = (p: MonthlyPlan, limitCents: number, token: string) =>
  request<MonthlyView>('/autoinvest/plan', authed('PUT', token, { ...p, limit_cents: limitCents }))

/** Removes a plan that holds nothing. */
export const removePlan = (id: number, token: string) => request<MonthlyView>(`/autoinvest/plan/${id}`, authed('DELETE', token, {}))

const shownPlan = (p: MonthlyPlan) => ({ id: p.id, holdings: p.holdings, amount_cents: p.amount_cents })

/** Allows real purchases of the plans that were shown. The server checks everything again. */
export const armMonthly = (phrase: string, shown: MonthlyPlan[], token: string) => post('arm', token, { phrase, plans: shown.map(shownPlan) })
export const disarmMonthly = (token: string) => post('disarm', token)

/** Makes a plan's purchase of this month right away; the server buys a month
 * only once, and nothing when the saved plan is no longer the one that was shown. */
export const buyMonth = (shown: MonthlyPlan, token: string) => post('buy', token, shownPlan(shown))

/** Sells everything one plan holds of a symbol and pauses that plan. */
export const sellHolding = (plan: number, symbol: string, token: string) => post('sell', token, { plan, symbol })

/** Takes the account as it is after a difference. */
export const acceptAccount = (token: string) => post('accept', token)
