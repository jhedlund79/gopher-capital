import { authed, request } from '@/services/request'
import type { MixPart, MixSimulation, PortfoliosView, Rebalance } from '@/types/invest'

export const getPortfolios = (signal?: AbortSignal) =>
  request<PortfoliosView>('/portfolios', { signal }).then((v) => {
    if (!v?.portfolios || !v.mixes) throw new Error('unexpected paper portfolios response')
    return v
  })

export const createPortfolio = (p: { name: string; capital_cents: number; holdings: MixPart[]; rebalance: Rebalance; days: number; now?: boolean }, token: string) =>
  request<PortfoliosView>('/portfolios', authed('POST', token, p))

export const deletePortfolio = (id: number, token: string) => request<PortfoliosView>(`/portfolios/${id}`, authed('DELETE', token))

export const placeOrder = (id: number, o: { symbol: string; side: 'buy' | 'sell'; amount_cents: number; all: boolean; now?: boolean; request_id?: string }, token: string) =>
  request<PortfoliosView>(`/portfolios/${id}/orders`, authed('POST', token, o))

/** Makes the waiting purchases at current prices instead of at the next close. */
export const buyWaitingNow = (id: number, token: string) => request<PortfoliosView>(`/portfolios/${id}/orders/now`, authed('POST', token))

export const cancelOrder = (id: number, order: number, token: string) =>
  request<PortfoliosView>(`/portfolios/${id}/orders/${order}`, authed('DELETE', token))

/** What a mix would have done over the past years. Nothing is saved. */
export const simulateMix = (m: { holdings: MixPart[]; rebalance: Rebalance; years: number }, token: string) =>
  request<MixSimulation>('/portfolios/simulate', authed('POST', token, m))
