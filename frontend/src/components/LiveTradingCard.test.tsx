import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { LiveView } from '@/types/live'
import { LiveTradingCard } from './LiveTradingCard'

const base = (over: Partial<LiveView> = {}): LiveView => ({
  active: true,
  dry_run: false,
  host: 'api.alpaca.markets',
  state: { armed: false, cap_cents: 0 },
  max_capital_cents: 10_000,
  exposure_cents: 2_500,
  phrase: 'ARM LIVE TRADING WITH $100.00',
  can_arm: true,
  blockers: [],
  tripwires: [],
  dry_run_orders: [],
  ...over,
})

afterEach(() => vi.unstubAllGlobals())

const token = { kind: 'auto', token: 'tok' } as const

describe('LiveTradingCard', () => {
  it('shows the lock when live is not configured', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify(base({ active: false, can_arm: false,
      blockers: ['TRADING_MODE=live and LIVE_TRADING_ENABLED=true are not both set'] })), { status: 200 }))))
    render(<LiveTradingCard token={token} />)
    expect(await screen.findByTestId('live-status')).toHaveTextContent('LOCKED')
    expect(screen.getByText(/are not both set/)).toBeInTheDocument()
    expect(screen.getByTestId('live-arm')).toBeDisabled()
  })

  it('lists dry-run orders', async () => {
    const v = base({ dry_run: true, can_arm: false, blockers: ['LIVE_DRY_RUN=true (orders are logged, not sent)'],
      dry_run_orders: [{ at: '2027-01-25T15:00:00Z', symbol: 'AAPL', side: 'buy', type: 'market', qty: '0.4', client_order_id: 'mt-1' }] })
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify(v), { status: 200 }))))
    render(<LiveTradingCard token={token} />)
    expect(await screen.findByTestId('live-status')).toHaveTextContent('DRY RUN')
    expect(screen.getByTestId('live-dry-run-orders')).toHaveTextContent('AAPL')
  })

  it('arms only after the exact phrase is typed', async () => {
    const calls: { url: string; body?: string }[] = []
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
      calls.push({ url, body: init?.body as string | undefined })
      if (url.endsWith('/live/arm')) return Promise.resolve(new Response(JSON.stringify({ armed: true, cap_cents: 10_000 }), { status: 200 }))
      return Promise.resolve(new Response(JSON.stringify(base()), { status: 200 }))
    }))
    render(<LiveTradingCard token={token} />)
    fireEvent.click(await screen.findByTestId('live-arm'))
    const confirm = await screen.findByTestId('live-arm-confirm')
    expect(confirm).toBeDisabled()
    fireEvent.change(screen.getByLabelText(/Type/), { target: { value: 'ARM LIVE TRADING WITH $250.00' } })
    expect(confirm).toBeDisabled()
    fireEvent.change(screen.getByLabelText(/Type/), { target: { value: 'ARM LIVE TRADING WITH $100.00' } })
    expect(confirm).toBeEnabled()
    fireEvent.click(confirm)
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/live/arm'))).toBe(true))
    expect(calls.find((c) => c.url.endsWith('/live/arm'))?.body).toContain('ARM LIVE TRADING WITH $100.00')
  })
})
