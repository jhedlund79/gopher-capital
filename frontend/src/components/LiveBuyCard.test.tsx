import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import type { PositionView } from '@/types/api'
import type { LiveView } from '@/types/live'
import { LiveBuyCard } from './LiveBuyCard'

const live = (over: Partial<LiveView>): LiveView => ({ active: true, dry_run: false, host: 'api.alpaca.markets', state: { armed: true, cap_cents: 10_000 },
  limits: { strategy_cents: 100_000, manual_cents: 100_000 }, phrase: '', can_arm: false, blockers: [], tripwires: [], dry_run_orders: [], ...over })
const ko: PositionView = { symbol: 'KO', qty: 1, cost_basis_cents: 7000, opened_at: '2027-01-25T15:00:00Z', mark: 71, mark_source: 'quote', market_value_cents: 7100, unrealized_pnl_cents: 100, manual: true }

let current: LiveView
let answers: (() => Promise<Response>)[]
let sent: { url: string; body: Record<string, unknown> }[]
beforeEach(() => {
  resetTokenCache()
  answers = []
  sent = []
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    if (url.includes('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ token: 'tok', configured: true })))
    if (init?.method !== 'POST') return Promise.resolve(new Response(JSON.stringify(current)))
    sent.push({ url, body: JSON.parse(String(init.body)) as Record<string, unknown> })
    return answers.shift()?.() ?? Promise.resolve(new Response(JSON.stringify({ status: 'sent', symbol: 'KO', qty: '0.7', filled_qty: '0.7', message: '' })))
  }))
})
afterEach(() => vi.unstubAllGlobals())
const show = (marketOpen = true, holdings: PositionView[] = []) => render(<TooltipProvider><LiveBuyCard holdings={holdings} marketOpen={marketOpen} /></TooltipProvider>)

it('is locked until the live account is on and armed', async () => {
  current = live({ active: false })
  const { unmount } = show()
  expect(await screen.findByText('LOCKED')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Buy now' })).toBeNull()
  unmount()
  current = live({ state: { armed: false, cap_cents: 0 } })
  show()
  expect(await screen.findByText(/not armed/)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Buy now' })).toBeDisabled()
})

it('never buys twice when the answer is lost, and starts afresh after a refusal', async () => {
  current = live({})
  answers = [
    () => Promise.reject(new TypeError('Failed to fetch')),
    () => Promise.resolve(new Response(JSON.stringify({ error: 'over the cap' }), { status: 409 })),
  ]
  show()
  const buy = await screen.findByRole('button', { name: 'Buy now' })
  await waitFor(() => expect(buy).toBeEnabled())
  fireEvent.click(buy)
  fireEvent.change(await screen.findByLabelText('Ticker'), { target: { value: 'ko' } })
  fireEvent.change(screen.getByLabelText('Amount ($)'), { target: { value: '50' } })
  for (const n of [1, 2, 3]) {
    const go = screen.getByRole('button', { name: 'Buy $50.00 of KO' })
    await waitFor(() => expect(go).toBeEnabled())
    fireEvent.click(go)
    await waitFor(() => expect(sent).toHaveLength(n))
    if (n === 2) expect(await screen.findByText('over the cap')).toBeInTheDocument()
  }
  expect(sent[0].body).toMatchObject({ symbol: 'KO', amount_cents: 5000 })
  expect(sent[1].body.request_id).toBe(sent[0].body.request_id)
  expect(sent[2].body.request_id).not.toBe(sent[0].body.request_id)
  expect(await screen.findByText(/0.7 of 0.7 shares filled/)).toBeInTheDocument()
})

it('sells a stock bought by hand, also while disarmed', async () => {
  current = live({ state: { armed: false, cap_cents: 0 } })
  show(true, [ko])
  const sell = await screen.findByRole('button', { name: 'Sell KO' })
  await waitFor(() => expect(sell).toBeEnabled())
  fireEvent.click(sell)
  fireEvent.click(await screen.findByRole('button', { name: 'Sell KO' }))
  await waitFor(() => expect(sent[0]).toEqual({ url: '/api/v1/live/sell', body: { symbol: 'KO' } }))
})
