import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { MarketStatus } from '@/types/api'
import { MarketPanel } from './MarketPanel'

const base: MarketStatus = {
  provider_configured: true,
  provider: 'alpaca',
  feed: 'iex',
  limitations: ['IEX feed: prices and volume come from the IEX exchange only.'],
  history_feed: 'sip',
  history_note: 'History downloads and backtests use the SIP feed (all US exchanges).',
  symbols: ['SPY', 'AAPL'],
  timeframe: '5Min',
  polling_enabled: true,
  market: {
    now: '2026-12-18T16:00:00Z',
    is_open: true,
    calendar_known: true,
    next_close: '2026-12-18T21:00:00Z',
    next_open: '2026-12-21T14:30:00Z',
    early_close: false,
  },
  last_sync: { started_at: '2026-12-18T15:59:00Z', finished_at: '2026-12-18T15:59:02Z', calendar: 'ok', bars: [], ok: true },
}

function mockStatus(s: MarketStatus) {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(s), { status: 200 })))
}

afterEach(() => vi.unstubAllGlobals())

describe('MarketPanel', () => {
  it('shows an open market with close time, universe and limitations', async () => {
    mockStatus(base)
    render(<MarketPanel />)
    expect(await screen.findByText('Market open')).toBeInTheDocument()
    expect(screen.getByText('Closes')).toBeInTheDocument()
    expect(screen.getByText(/Dec 18.*4:00\s?PM EST/)).toBeInTheDocument()
    expect(screen.getByText('Universe').parentElement).toHaveTextContent('2')
    expect(screen.getByText(/IEX exchange only/)).toBeInTheDocument()
    expect(screen.getByText('History feed')).toBeInTheDocument()
    expect(screen.getByText(/backtests use the SIP feed/)).toBeInTheDocument()
    expect(screen.getByText(/ALPACA_DATA_FEED=sip/)).toBeInTheDocument()
    expect(fetch).toHaveBeenCalledWith('/api/v1/market/status', expect.anything())
  })

  it('shows a closed market with the next open', async () => {
    mockStatus({ ...base, market: { ...base.market, is_open: false } })
    render(<MarketPanel />)
    expect(await screen.findByText('Market closed')).toBeInTheDocument()
    expect(screen.getByText('Next open')).toBeInTheDocument()
    expect(screen.getByText(/Dec 21.*9:30\s?AM EST/)).toBeInTheDocument()
  })

  it('explains when Alpaca keys are missing', async () => {
    mockStatus({ ...base, provider_configured: false, polling_enabled: false, market: { ...base.market, calendar_known: false } })
    render(<MarketPanel />)
    expect(await screen.findByText('Alpaca keys not configured')).toBeInTheDocument()
    expect(screen.getByText('Calendar unknown')).toBeInTheDocument()
    expect(screen.getByText('Polling off')).toBeInTheDocument()
  })
})
