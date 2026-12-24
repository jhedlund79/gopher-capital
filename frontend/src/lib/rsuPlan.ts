// Sale planner for company stock (D-080): what a sale would cost in tax, and
// keeping the shares next to moving them into an index fund. It only
// calculates; it places no order and sends nothing anywhere. Estimates, not
// tax advice.
import type { RsuLot, RsuView } from '@/types/rsu'

/** Tax rates as fractions. "short" and "long" are the holding periods. */
export interface TaxRates {
  short: number // federal bracket for ordinary income
  long: number // federal rate for long-term gains
  niit: boolean // the 3.8% net investment income tax applies
  stateShort: number
  stateLong: number
}

/** Net investment income tax (IRS Topic 559). */
export const NIIT = 0.038

/** What the IRS publishes for each year. The top of the 0% and 15% rates is
 * taxable income (Rev. Proc. 2025-32 and 2026-35, section on maximum capital
 * gains rate); niit is modified adjusted gross income and does not follow
 * inflation. Add a year when the IRS publishes it, usually in the autumn. */
export const LONG_TERM_LIMITS: Record<number, { status: string; zero: number; fifteen: number; niit: number }[]> = {
  2026: [
    { status: 'Single', zero: 49_450, fifteen: 545_500, niit: 200_000 },
    { status: 'Married, joint return', zero: 98_900, fifteen: 613_700, niit: 250_000 },
    { status: 'Married, separate returns', zero: 49_450, fifteen: 306_850, niit: 125_000 },
    { status: 'Head of household', zero: 66_200, fifteen: 579_600, niit: 200_000 },
  ],
  2027: [
    { status: 'Single', zero: 51_050, fifteen: 563_200, niit: 200_000 },
    { status: 'Married, joint return', zero: 102_100, fifteen: 633_600, niit: 250_000 },
    { status: 'Married, separate returns', zero: 51_050, fifteen: 316_800, niit: 125_000 },
    { status: 'Head of household', zero: 68_350, fifteen: 598_400, niit: 200_000 },
  ],
}

/** The published limits for a year, or the closest year there is. */
export function limitsFor(year: number) {
  const years = Object.keys(LONG_TERM_LIMITS).map(Number)
  const y = Math.min(Math.max(year, Math.min(...years)), Math.max(...years))
  return { year: y, rows: LONG_TERM_LIMITS[y] }
}

const longRate = (r: TaxRates) => r.long + r.stateLong + (r.niit ? NIIT : 0)

/** Short-term and long-term results are netted first; what is left over is
 * taxed at the rate of the side it came from. */
function netted(short: number, long: number, shortTax: number, longTax: number): number {
  if (short > 0 && long > 0) return short * shortTax + long * longTax
  const net = short + long
  return net <= 0 ? 0 : net * (short > 0 ? shortTax : longTax)
}

/** Whether shares of this vest can be planned: vested, held, price known. */
export const plannable = (l: RsuLot) => !l.upcoming && l.held > 0 && l.gain_cents !== null

const daysApart = (a: string, b: string) => Math.abs(Date.parse(a) - Date.parse(b)) / 86_400_000

/** A loss may be postponed (wash sale) when other shares of the company were
 * or will be received within 30 days before or after the sale and are kept. A
 * vest counts: IRS Publication 550, Wash Sales, example 2. The unsold rest of
 * the same vest does not (Rev. Rul. 56-602). */
function washSale(l: RsuLot, sell: Record<number, number>, lots: RsuLot[], today: string): boolean {
  return lots.some((x) => x.id !== l.id && daysApart(x.date, today) <= 30 && (x.upcoming || x.held - (sell[x.id] ?? 0) > 0))
}

export interface PlannedLot {
  id: number
  shares: number
  value: number // cents
  basis: number
  gain: number
  longTerm: boolean
  wash: boolean // a loss, probably postponed and so left out of the tax
  /** Only for a short-term gain that would be taxed less later. */
  wait: { until: string; saves: number; fall: number } | null
}

export interface SalePlan {
  lots: PlannedLot[]
  shares: number
  value: number
  basis: number
  shortGain: number // without losses that are probably postponed
  longGain: number
  postponedLoss: number // positive cents
  unusedLoss: number // positive cents: losses beyond the gains of this sale
}

/** Adds up a sale today of the given number of shares per vest. */
export function planSale(v: RsuView, sell: Record<number, number>, rates: TaxRates | null): SalePlan {
  const p: SalePlan = { lots: [], shares: 0, value: 0, basis: 0, shortGain: 0, longGain: 0, postponedLoss: 0, unusedLoss: 0 }
  for (const l of v.lots) {
    const n = sell[l.id] ?? 0
    if (!plannable(l) || !(n > 0)) continue
    const part = Math.min(1, n / l.held)
    const value = Math.round(l.value_cents * part)
    const basis = Math.round(l.basis_cents * part)
    const gain = value - basis
    const wash = gain < 0 && washSale(l, sell, v.lots, v.today)
    p.lots.push({ id: l.id, shares: n, value, basis, gain, longTerm: l.long_term, wash, wait: null })
    p.shares += n
    p.value += value
    p.basis += basis
    if (wash) p.postponedLoss -= gain
    else if (l.long_term) p.longGain += gain
    else p.shortGain += gain
  }
  p.unusedLoss = Math.max(0, -(p.shortGain + p.longGain))
  if (rates) for (const l of p.lots) if (!l.longTerm && l.gain > 0) l.wait = waiting(l, v.lots.find((x) => x.id === l.id)!.long_term_on, p, rates)
  return p
}

/** What the plan's tax would drop by if this vest's gain were long-term, at
 * today's price, and the fall in price until then that would cancel it. */
function waiting(l: PlannedLot, until: string, p: SalePlan, r: TaxRates): PlannedLot['wait'] {
  const saves = saleTax(p, r) - saleTax({ shortGain: p.shortGain - l.gain, longGain: p.longGain + l.gain }, r)
  // A dollar less gain by then costs a dollar, less the tax it would have had.
  return saves > 0 ? { until, saves, fall: saves / (1 - longRate(r)) / l.value } : null
}

/** Estimated tax on the sale: federal, state and net investment income tax. */
export function saleTax(p: Pick<SalePlan, 'shortGain' | 'longGain'>, r: TaxRates): number {
  const niit = r.niit ? NIIT * Math.max(0, p.shortGain + p.longGain) : 0
  return Math.round(netted(p.shortGain, p.longGain, r.short, r.long) + netted(p.shortGain, p.longGain, r.stateShort, r.stateLong) + niit)
}

export interface Outcome {
  start: number // invested on day one, cents
  end: number // before tax
  tax: number // when sold at the end
  net: number
}

export interface Comparison {
  keep: Outcome
  move: Outcome
  /** Yearly stock growth at which both end the same. Below it, moving wins. */
  breakEven: number
}

/** Both choices after some years, sold at the end at the long-term rate.
 * Growth is per year with dividends reinvested; tax on dividends along the way
 * is left out for both. Losses the sale could not use (unusedLoss and
 * postponedLoss) count against the fund's gain at the end, as they would count
 * against the stock's when it is kept. */
export function compare(value: number, basis: number, taxNow: number, lossLeft: number, r: TaxRates, years: number, stockGrowth: number, fundGrowth: number): Comparison {
  const t = longRate(r)
  const outcome = (start: number, cost: number, growth: number): Outcome => {
    const end = start * (1 + growth) ** years
    const tax = Math.max(0, end - cost) * t
    return { start: Math.round(start), end: Math.round(end), tax: Math.round(tax), net: Math.round(end - tax) }
  }
  const invested = value - taxNow
  const move = outcome(invested, invested + lossLeft, fundGrowth)
  const end = invested * (1 + fundGrowth) ** years
  const net = end - Math.max(0, end - invested - lossLeft) * t
  const needed = net <= basis ? net : (net - t * basis) / (1 - t)
  return { keep: outcome(value, basis, stockGrowth), move, breakEven: (needed / value) ** (1 / years) - 1 }
}
