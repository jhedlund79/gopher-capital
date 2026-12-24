import { num } from '@/lib/format'
import { need } from '@/lib/utils'
import type { MixPart } from '@/types/invest'

/** One line of the mix form, as typed. */
export interface MixRow {
  key: number
  symbol: string
  pct: string
}
let nextKey = 0
export const mixRow = (symbol = '', pct = ''): MixRow => ({ key: nextKey++, symbol, pct })

export const rowsOf = (mix: MixPart[]) => mix.map((h) => mixRow(h.symbol, String(h.weight_bps / 100)))

/** "60% VTI, 40% BND", or just the ticker when it is all of it. */
export const mixText = (mix: MixPart[]) =>
  mix.length === 1 ? mix[0].symbol : mix.map((h) => `${h.weight_bps / 100}% ${h.symbol}`).join(', ')

/** The filled-in rows as a mix; throws a message for the form. */
export function toMix(rows: MixRow[]): MixPart[] {
  const out = rows.filter((r) => r.symbol.trim() || r.pct.trim()).map((r) => {
    const symbol = r.symbol.trim().toUpperCase()
    const weight = Math.round(num(r.pct) * 100)
    need(symbol !== '', 'Enter a ticker on every line, or remove the line.')
    need(weight >= 1 && weight <= 10_000, `Enter a share of 0.01 to 100% for ${symbol}.`)
    return { symbol, weight_bps: weight }
  })
  need(out.reduce((s, x) => s + x.weight_bps, 0) <= 10_000, 'The shares add up to more than 100%.')
  return out
}

/** Tickers in equal parts; whole hundredths of a percent, never above 100. */
export const evenRows = (symbols: string[]) => symbols.map((s) => mixRow(s, String(Math.floor(10_000 / symbols.length) / 100)))
