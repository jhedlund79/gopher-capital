import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { RSU_PLAN_KEY, RsuPlanner } from '@/components/RsuPlanner'
import type { RsuLot, RsuView } from '@/types/rsu'

const lot = (id: number, date: string, price: number, over: Partial<RsuLot>): RsuLot => ({
  id, date, grant: '', shares: 10, withheld: 0, withheld_known: true, price, source: 'manual', upcoming: false, sold: 0, held: 10, income_cents: 0, basis_cents: price * 1000,
  value_cents: 300_000, gain_cents: 300_000 - price * 1000, long_term_on: '2027-03-03', long_term: false, days_to_long_term: 72, needs_price: false, sales: [], ...over,
})
const view = {
  settings: { symbol: 'AXP', other_savings_cents: 1_400_000 }, quote: { price: 300, date: '2026-12-18' }, today: '2026-12-21',
  lots: [lot(2, '2026-03-02', 200, {}), lot(1, '2025-03-03', 200, { long_term: true })],
  totals: { value_cents: 600_000, share_of_savings: 0.3 },
} as unknown as RsuView
const rates = { long: '15', short: '24', niit: 'no', stateLong: '3', stateShort: '4' }
const save = (over: object = {}) => localStorage.setItem(RSU_PLAN_KEY, JSON.stringify({ ...rates, ...over }))
beforeEach(() => localStorage.clear())

it('asks for the tax rates instead of guessing them', () => {
  render(<RsuPlanner v={view} />)
  expect(screen.getByTestId('rsu-plan-result')).toHaveTextContent('Choose your tax rates')
  expect(screen.getByTestId('rsu-compare')).toHaveTextContent('Choose your tax rates above')
  expect(screen.getByTestId('rsu-plan-lots')).not.toHaveTextContent('Waiting until')
})

it('shows tax, waiting and the share of savings, and follows the shares picked', () => {
  save()
  const fetch = vi.fn()
  vi.stubGlobal('fetch', fetch)
  render(<RsuPlanner v={view} />)
  const result = screen.getByTestId('rsu-plan-result')
  expect(result).toHaveTextContent('$460.00') // 18% and 28% of $1,000 each
  expect(result).toHaveTextContent('Now 30.0%')
  expect(screen.getByTestId('rsu-plan-lots')).toHaveTextContent('Waiting until Mar 3, 2027 would save about $100.00')
  fireEvent.click(screen.getByRole('button', { name: 'Long-term only' }))
  expect(result).toHaveTextContent('$180.00')
  expect(result).toHaveTextContent('15.1%') // $3,000 of $19,820
  fireEvent.change(screen.getByLabelText('Shares to sell from the Mar 3, 2025 vest'), { target: { value: '11' } })
  expect(screen.getByText(/Enter at most the shares you hold/)).toBeInTheDocument()
  expect(result).toHaveTextContent('Nothing to sell')
  expect(fetch).not.toHaveBeenCalled() // nothing leaves the browser
  vi.unstubAllGlobals()
})

it('compares both choices and remembers the inputs', () => {
  save()
  const { unmount } = render(<RsuPlanner v={view} />)
  const c = within(screen.getByTestId('rsu-compare'))
  expect(c.getByText(/keeping ends/)).toBeInTheDocument() // same growth: the tax paid now costs a little
  fireEvent.change(c.getByLabelText('AXP growth a year (%)'), { target: { value: '2' } })
  expect(c.getByText(/moving ends/)).toBeInTheDocument()
  fireEvent.change(c.getByLabelText('Years'), { target: { value: '2.5' } })
  expect(c.getByRole('alert')).toBeInTheDocument()
  unmount()
  render(<RsuPlanner v={view} />)
  expect(screen.getByLabelText('AXP growth a year (%)')).toHaveValue('2')
})

it('survives broken saved inputs and a missing price', () => {
  localStorage.setItem(RSU_PLAN_KEY, '{"long": 5')
  render(<RsuPlanner v={{ ...view, quote: { price: 0, date: '' } }} />)
  expect(screen.getByText(/needs the latest price/)).toBeInTheDocument()
})
