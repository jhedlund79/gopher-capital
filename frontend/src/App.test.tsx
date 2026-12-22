import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { events, fills, orders, simView, trades } from '@/test/fixtures'

import App from './App'

vi.mock('lightweight-charts', () => {
  const series = { setData: vi.fn(), applyOptions: vi.fn() }
  const chart = {
    addSeries: vi.fn(() => series), priceScale: vi.fn(() => ({ applyOptions: vi.fn() })),
    timeScale: vi.fn(() => ({ fitContent: vi.fn() })), remove: vi.fn(),
  }
  return { createChart: vi.fn(() => chart), createSeriesMarkers: vi.fn(), AreaSeries: {}, CandlestickSeries: {}, HistogramSeries: {}, ColorType: { Solid: 'solid' } }
})

function api(url: string) {
  if (url.includes('/simulation')) return simView
  if (url.includes('/trades')) return { trades, fills }
  if (url.includes('/orders')) return { orders }
  if (url.includes('/risk/events')) return { events }
  if (url.includes('/portfolio')) return { snapshots: [], day_pnl_cents: 0 }
  if (url.includes('/market/status'))
    return { provider_configured: true, provider: 'alpaca', feed: 'iex', limitations: [], symbols: ['SPY', 'AAPL'], timeframe: '5Min',
      polling_enabled: true, market: { now: '2026-12-21T15:00:00Z', is_open: true, calendar_known: true, early_close: false } }
  if (url.includes('/alerts')) return { alerts: [] }
  if (url.includes('/health')) return { status: 'ok', version: 'dev', time: '', database: 'ok', schema_version: 5, trading_mode: 'simulation', live_trading_enabled: false }
  if (/\/(settings|safeguards)/.test(url)) return null // still loading
  return {}
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn((url: string) => Promise.resolve(new Response(JSON.stringify(api(url)), { status: 200 }))))
  vi.stubGlobal('matchMedia', vi.fn(() => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() })))
})
afterEach(() => {
  vi.unstubAllGlobals()
  window.location.hash = ''
})

describe('App', () => {
  it('renders the overview with navigation and KPIs', async () => {
    render(<App />)
    expect(await screen.findByText('$1,001.90')).toBeInTheDocument()
    expect(screen.getAllByText('Positions & orders').length).toBeGreaterThan(0)
    expect((await screen.findAllByText('Market open')).length).toBeGreaterThan(0)
  })

  it('routes to risk & controls by hash', async () => {
    window.location.hash = '#/controls'
    render(<App />)
    expect(await screen.findByText('Simulation controls')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Safeguards' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Emergency stop/ })).toBeDisabled() // no token yet
  })
})
