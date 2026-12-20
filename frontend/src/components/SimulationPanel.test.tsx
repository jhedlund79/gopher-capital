import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { SimulationPanel } from './SimulationPanel'

const view = {
  session: { id: 's', name: '', status: 'running', starting_capital_cents: 100000, duration_days: 30, market_data_feed: 'iex',
    started_at: '2026-12-21T15:00:00Z', ends_at: '2027-01-20T15:00:00Z' },
  account: { id: 'a', starting_cash_cents: 100000, cash_cents: 79990, realized_pnl_cents: 177, fees_cents: 1 },
  valuation: { cash_cents: 79990, positions_value_cents: 20200, equity_cents: 100190, unrealized_pnl_cents: 190, realized_pnl_cents: 177,
    positions: [{ symbol: 'AAPL', qty: 2, cost_basis_cents: 20010, stop_cents: 9900, target_cents: 10300, opened_at: '2026-12-21T15:00:00Z',
      mark: 101, mark_source: 'quote', market_value_cents: 20200, unrealized_pnl_cents: 190 }] },
  day: { date: '2026-12-21', start_equity_cents: 100000, halted: true, halt_reason: 'daily loss $10.00 reached' },
  day_pnl_cents: -1000, trades_today: 1, open_orders: 0, market_open: true,
  limits: { max_open_positions: 2, max_exposure_cents: 50000, risk_per_trade_max_cents: 500, daily_loss_limit_cents: 1000, max_trades_per_day: 3 },
  execution: { slippage_bps: 5, sell_fee_bps: 0.3, partial_fills: true }, feed: 'iex',
}
const trades = [{ id: 1, symbol: 'MSFT', qty: 1, entry_price: 400, exit_price: 398.5, net_pnl_cents: -151, fees_cents: 1, exit_reason: 'end_of_day', closed_at: '2026-12-21T20:52:00Z' }]
const events = [{ id: 1, occurred_at: '2026-12-21T16:00:00Z', kind: 'entry_rejected', symbol: 'NVDA', blocking: true, message: 'max_open_positions: 2 open (max 2)' }]

afterEach(() => vi.unstubAllGlobals())

describe('SimulationPanel', () => {
  it('shows equity, halt, positions, trades and risk events', async () => {
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      const body = url.includes('/trades') ? { trades } : url.includes('/risk/events') ? { events } : view
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }))
    }))
    render(<SimulationPanel />)
    expect(await screen.findByText('$1,001.90')).toBeInTheDocument()
    expect(screen.getByText('Trading halted for today')).toBeInTheDocument()
    expect(screen.getByText('AAPL')).toBeInTheDocument()
    expect(await screen.findByText('end of day')).toBeInTheDocument()
    expect(screen.getByText('−$1.51')).toBeInTheDocument()
    expect(await screen.findByText('max_open_positions: 2 open (max 2)')).toBeInTheDocument()
  })

  it('explains how to start when there is no session', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify({ ...view, session: null }), { status: 200 }))))
    render(<SimulationPanel />)
    expect(await screen.findByText(/No simulation yet/)).toBeInTheDocument()
  })
})
