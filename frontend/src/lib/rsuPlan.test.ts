import { expect, it } from 'vitest'

import { compare, limitsFor, planSale, saleTax, type TaxRates } from '@/lib/rsuPlan'
import type { RsuLot, RsuView } from '@/types/rsu'

const lot = (id: number, date: string, held: number, price: number, over: Partial<RsuLot> = {}): RsuLot => ({
  id, date, grant: '', shares: held, withheld: 0, withheld_known: true, price, source: 'manual', upcoming: false, sold: 0, held, income_cents: 0,
  basis_cents: held * price * 100, value_cents: held * 30_000, gain_cents: held * (30_000 - price * 100), long_term_on: '2027-03-02', long_term: false,
  days_to_long_term: 70, needs_price: false, sales: [], ...over,
})
const view = (...lots: RsuLot[]) => ({ settings: { symbol: 'AXP', other_savings_cents: null }, quote: { price: 300, date: '2026-12-18' }, today: '2026-12-21', lots } as unknown as RsuView)
const rates: TaxRates = { short: 0.24, long: 0.15, niit: false, stateShort: 0.04, stateLong: 0.03 }
const long = { long_term: true }

it('taxes each holding period at its own rate', () => {
  const p = planSale(view(lot(1, '2025-03-01', 10, 200, long), lot(2, '2026-03-01', 10, 250)), { 1: 10, 2: 5 }, rates)
  expect(p).toMatchObject({ shares: 15, value: 450_000, basis: 325_000, longGain: 100_000, shortGain: 25_000, unusedLoss: 0 })
  expect(saleTax(p, rates)).toBe(18_000 + 7_000) // 18% of $1,000 and 28% of $250
  expect(saleTax(p, { ...rates, niit: true })).toBe(25_000 + 4_750)
})

it('nets a loss of one holding period against a gain of the other', () => {
  expect(saleTax({ shortGain: -40_000, longGain: 100_000 }, rates)).toBe(10_800) // $600 at 18%
  expect(saleTax({ shortGain: 100_000, longGain: -40_000 }, rates)).toBe(16_800) // $600 at 28%
  expect(saleTax({ shortGain: 10_000, longGain: -40_000 }, { ...rates, niit: true })).toBe(0)
  const p = planSale(view(lot(1, '2025-03-01', 10, 320, long)), { 1: 10 }, rates)
  expect(p.unusedLoss).toBe(20_000)
})

it('leaves out a loss when a vest is within 30 days of the sale', () => {
  const loss = lot(1, '2025-03-01', 10, 320, long)
  const vest = (date: string) => lot(2, date, 5, 0, { upcoming: date > '2026-12-21', gain_cents: null })
  for (const [date, wash] of [['2027-01-20', true], ['2027-01-21', false], ['2026-11-21', true], ['2026-11-20', false]] as const) {
    const p = planSale(view(loss, vest(date)), { 1: 10 }, rates)
    expect([date, p.lots[0].wash, p.postponedLoss, p.longGain]).toEqual([date, wash, wash ? 20_000 : 0, wash ? 0 : -20_000])
  }
  const fresh = lot(3, '2026-12-01', 10, 320)
  expect(planSale(view(fresh), { 3: 4 }, rates).lots[0].wash).toBe(false) // the rest of the same vest does not count
  const twin = lot(4, '2026-12-01', 10, 320)
  expect(planSale(view(fresh, twin), { 3: 10, 4: 10 }, rates)).toMatchObject({ postponedLoss: 0, shortGain: -40_000 }) // no new shares are left
  expect(planSale(view(fresh, twin), { 3: 10, 4: 9 }, rates).lots.map((l) => l.wash)).toEqual([true, false])
})

it('says what waiting for the long-term rate saves and the fall that cancels it', () => {
  const v = view(lot(1, '2026-03-01', 10, 200))
  const w = planSale(v, { 1: 10 }, rates).lots[0].wait!
  expect(w).toMatchObject({ until: '2027-03-02', saves: 10_000 }) // 28% − 18% of $1,000
  const later = 300_000 * (1 - w.fall)
  expect(later - (later - 200_000) * 0.18).toBeCloseTo(300_000 - 100_000 * 0.28, 4)
  expect(planSale(v, { 1: 10 }, { ...rates, short: 0.1, stateShort: 0 }).lots[0].wait).toBeNull()
  expect(planSale(v, { 1: 10 }, null).lots[0].wait).toBeNull()
  // A loss elsewhere in the sale already covers the gain, or part of it.
  const withLoss = (price: number) => planSale(view(lot(1, '2026-03-01', 10, 200), lot(2, '2025-03-01', 10, price, long)), { 1: 10, 2: 10 }, rates).lots[0].wait
  expect(withLoss(400)).toBeNull()
  expect(withLoss(340)).toMatchObject({ saves: 6_000 }) // 10% of the $600 left
})

it('skips vests that cannot be sold or have no price', () => {
  const v = view(lot(1, '2027-03-01', 10, 0, { upcoming: true }), lot(2, '2025-03-01', 10, 0, { gain_cents: null, needs_price: true }), lot(3, '2025-03-01', 10, 200, long))
  expect(planSale(v, { 1: 10, 2: 10, 3: 0 }, rates).lots).toEqual([])
})

it('compares keeping with moving, and finds the growth where they end the same', () => {
  const c = compare(300_000, 200_000, 18_000, 0, rates, 10, 0.07, 0.07)
  expect(c.keep.end).toBe(Math.round(300_000 * 1.07 ** 10))
  expect(c.keep.net).toBe(Math.round(c.keep.end - (c.keep.end - 200_000) * 0.18))
  expect(c.move.start).toBe(282_000)
  expect(c.breakEven).toBeLessThan(0.07) // paying the tax now costs something
  for (const [basis, tax, loss, fund] of [[200_000, 18_000, 0, 0.07], [350_000, 0, 50_000, 0.01], [200_000, 18_000, 0, -0.1], [0, 60_000, 0, 0.05]]) {
    const b = compare(300_000, basis, tax, loss, rates, 10, 0, fund).breakEven
    const same = compare(300_000, basis, tax, loss, rates, 10, b, fund)
    expect(Math.abs(same.keep.net - same.move.net)).toBeLessThanOrEqual(1)
  }
})

it('treats a loss the same way for both choices', () => {
  const c = compare(300_000, 350_000, 0, 50_000, rates, 10, 0.07, 0.07)
  expect(c.move.net).toBe(c.keep.net)
  expect(c.breakEven).toBeCloseTo(0.07, 10)
})

it('uses the closest published year for the tax limits', () => {
  expect(limitsFor(2026).rows[1]).toMatchObject({ zero: 98_900, fifteen: 613_700 })
  expect(limitsFor(2027).rows[1]).toMatchObject({ zero: 102_100, fifteen: 633_600 })
  expect(limitsFor(2030).year).toBe(2027)
})
