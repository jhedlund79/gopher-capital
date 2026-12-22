import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { Readiness, SafeguardsView } from '@/types/safeguards'
import { LiveReadinessCard } from './LiveReadinessCard'
import type { TokenState } from '@/lib/token'
import { KillSwitchPanel, SafeguardsCard, useSafeguards } from './SafeguardsCard'

const view = (over: Partial<SafeguardsView> = {}): SafeguardsView => ({
  kill_switch: { engaged: false, flattened: false },
  reconciliation: { halted: false, problems: [], broker: 'alpaca_paper', mismatch_streak: 0, checked_at: '2026-12-18T15:00:00Z' },
  config: { max_order_notional_cents: 25_000, price_collar_bps: 50, max_quote_age_seconds: 30, enforce_settlement: true, flatten_on_kill: false,
    max_weekly_loss_pct: 5, max_drawdown_pct: 10, max_entries_per_minute: 4, max_orders_per_day: 20 },
  loss_limits: { account_id: 'acct1', peak_equity_cents: 100_500, halted: false, equity_cents: 100_000, week_start_equity_cents: 100_200,
    weekly_loss_pct: 0.2, drawdown_pct: 0.5, orders_today: 3, entries_last_minute: 0, checked_at: '2026-12-18T15:00:00Z' },
  account: {
    source: 'alpaca_paper', type: 'cash', multiplier: 1, cash_cents: 100_000, buying_power_cents: 90_000,
    non_marginable_buying_power_cents: 90_000, equity_cents: 100_000, unsettled_proceeds_cents: 10_000, settled_cash_cents: 90_000,
    blocked: false, day_trade: { reported: false, blocked: false, note: 'Cash account: no PDT limit.' }, fetched_at: '2026-12-18T15:00:00Z',
  },
  broker: 'alpaca_paper',
  trading_mode: 'paper',
  live_trading_enabled: false,
  ...over,
})

afterEach(() => vi.unstubAllGlobals())

/** The two cards as Risk & controls shows them: kill switch first, then the guards. */
function Both({ token }: { token: TokenState }) {
  const [v, , reload] = useSafeguards()
  return <>{v && <KillSwitchPanel view={v} token={token} onChange={reload} />}<SafeguardsCard token={token} /></>
}

describe('SafeguardsCard', () => {
  it('shows loss limits, broker-held stops and a margin account traded as cash', async () => {
    const v = view({
      account: { ...view().account!, broker_type: 'margin', multiplier: 4 },
      reconciliation: { ...view().reconciliation, cash_drift_cents: 12 },
    })
    const stops = {
      enabled: true,
      active: [{ client_id: 'mt-stop-x', account_id: 'acct1', symbol: 'AAPL', seq: 1, qty: 1_500_000, stop_cents: 9_850, status: 'working',
        broker_status: 'new', filled_qty: 0, created_at: '2026-12-18T15:00:00Z', updated_at: '2026-12-18T15:00:00Z' }],
      recent: [],
    }
    vi.stubGlobal('fetch', vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.endsWith('/broker/stops') ? stops : v), { status: 200 }))))
    render(<SafeguardsCard token={{ kind: 'auto', token: 't0k' }} />)
    const limits = await screen.findByTestId('loss-limits')
    expect(limits).toHaveTextContent('Within limits')
    expect(limits).toHaveTextContent('limit 5.0%')
    expect(screen.getByTestId('broker-type-note')).toHaveTextContent('traded as cash')
    expect(screen.getByText(/cash drift \$0\.12/)).toBeInTheDocument()
    const st = screen.getByTestId('protective-stops')
    await waitFor(() => expect(st).toHaveTextContent('1 working'))
    expect(st).toHaveTextContent('AAPL')
    expect(st).toHaveTextContent('$98.50')
    expect(screen.getByLabelText('Max drawdown (%)')).toHaveValue(10)
  })

  it('shows the paper broker and engages the kill switch with the bearer token', async () => {
    let state = view()
    const calls: { method: string; url: string; body?: string; auth?: string }[] = []
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
      const auth = (init?.headers as Record<string, string> | undefined)?.Authorization
      calls.push({ method: init?.method ?? 'GET', url, body: init?.body as string | undefined, auth })
      if (init?.method === 'POST' && url.endsWith('/safeguards/kill-switch')) {
        state = view({ kill_switch: { engaged: true, reason: 'unexpected fills', source: 'dashboard', flattened: false, at: '2026-12-18T15:01:00Z' } })
        return Promise.resolve(new Response(JSON.stringify(state.kill_switch), { status: 200 }))
      }
      return Promise.resolve(new Response(JSON.stringify(state), { status: 200 }))
    }))
    render(<Both token={{ kind: 'auto', token: 't0k' }} />)
    const card = await screen.findByTestId('safeguards-card')
    expect(within(card).getByText('ALPACA PAPER')).toBeInTheDocument()
    expect(await screen.findByTestId('kill-switch')).toHaveTextContent('Kill switch off')
    expect(within(card).getByText('Clean')).toBeInTheDocument()
    expect(within(card).getAllByText('$900.00').length).toBeGreaterThan(0); expect(within(card).getByText('Buying power')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Engage kill switch/ }))
    fireEvent.change(await screen.findByLabelText('Reason'), { target: { value: 'unexpected fills' } })
    fireEvent.click(screen.getByRole('button', { name: /^Engage$/ }))
    await waitFor(() => expect(screen.getByRole('button', { name: /Release/ })).toBeInTheDocument())
    const post = calls.find((c) => c.method === 'POST')
    expect(post?.auth).toBe('Bearer t0k')
    expect(JSON.parse(post?.body ?? '{}')).toEqual({ engaged: true, source: 'dashboard', reason: 'unexpected fills', flatten: false })
    expect(screen.getByText(/All new entries are blocked/)).toBeInTheDocument()
  })

  it('disables controls without a token and shows a halt', async () => {
    const halted = view({
      reconciliation: { halted: true, problems: ['AAPL: local 2 shares, broker 3'], broker: 'alpaca_paper', mismatch_streak: 2 },
    })
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify(halted), { status: 200 }))))
    render(<Both token={{ kind: 'missing' }} />)
    expect(await screen.findByText('Halted')).toBeInTheDocument()
    expect(screen.getByText('AAPL: local 2 shares, broker 3')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Engage kill switch/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: /Clear halt/ })).toBeDisabled()
  })

  it('fails closed when the account cannot be read', async () => {
    vi.stubGlobal('fetch', vi.fn(() =>
      Promise.resolve(new Response(JSON.stringify(view({ account: undefined, account_error: 'alpaca timeout' })), { status: 200 }))))
    render(<SafeguardsCard token={{ kind: 'auto', token: 't' }} />)
    expect(await screen.findByText('Broker account unavailable')).toBeInTheDocument()
    expect(screen.getByText(/alpaca timeout/)).toBeInTheDocument()
  })
})

describe('LiveReadinessCard', () => {
  it('lists what is met and what is still missing', async () => {
    const r: Readiness = {
      live_trading_allowed: false, summary: 'Live trading stays locked.', met: 1, total: 2, checked_at: '2026-12-18T15:00:00Z',
      items: [
        { id: 'kill_switch', title: 'Kill switch tested', status: 'met', detail: 'Tested today.' },
        { id: 'paper_days', title: '30 paper trading days', status: 'not_met', detail: '3 of 30.' },
      ],
    }
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify(r), { status: 200 }))))
    render(<LiveReadinessCard tradingMode="paper" liveEnabled={false} />)
    expect(await screen.findByText('1 of 2 requirements met')).toBeInTheDocument()
    expect(screen.getByText('All needed to arm')).toBeInTheDocument()
    expect(screen.getByText('30 paper trading days').closest('li')).toHaveAttribute('data-status', 'not_met')
  })
})
