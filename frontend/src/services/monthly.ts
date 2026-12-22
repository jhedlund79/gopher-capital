import { authed, request } from '@/services/request'

export interface MonthHoldings {
  name: string
  from: string
  to: string
  value_cents: number
  return: number
  benchmark: number
  against?: string
  partial?: boolean
}

export interface MonthlyReport {
  month: string
  complete: boolean
  generated_at: string
  real_money: boolean
  title: string
  text: string
  trading?: {
    from: string
    to: string
    end_equity_cents: number
    pnl_cents: number
    return: number
    trades: number
    wins: number
    data_cost_cents: number
    benchmark?: number
  }
  longterm?: MonthHoldings
  daily?: MonthHoldings
}

export interface StoredMonthly {
  month: string
  sent_at?: string
  phone: boolean // it also reached the phone
  report: MonthlyReport
}

export const getMonthlyReports = (signal?: AbortSignal) => request<{ reports: StoredMonthly[] }>('/reports/monthly', { signal })

export const sendMonthSoFar = (token: string) =>
  request<{ report: MonthlyReport; channels: string[] | null; failed: string[] | null }>('/reports/monthly/send', authed('POST', token))
