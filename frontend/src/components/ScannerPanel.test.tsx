import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { ScanResult, Signal } from '@/types/api'
import { ScannerPanel } from './ScannerPanel'

const scan: ScanResult = {
  ran_at: '2026-12-18T16:00:00Z',
  live: true,
  session_date: '2026-12-18',
  strategy_id: 'momentum',
  params_hash: 'abc',
  timeframe: '5Min',
  symbols: [
    {
      symbol: 'AAPL',
      new_signal: true,
      evaluation: {
        symbol: 'AAPL', price: 250, action: 'ENTER_LONG', score: 0.7,
        indicators: { close: 250, rsi: 61.2, relative_volume: 2.4, momentum: 0.004, vwap: 249 },
        entry_checks: [], exit_checks: [],
      },
    },
    {
      symbol: 'MSFT',
      new_signal: false,
      evaluation: {
        symbol: 'MSFT', price: 400, action: 'NONE', score: 0,
        indicators: { close: 400 },
        entry_checks: [{ name: 'relative_volume', passed: false, detail: '' }], exit_checks: [],
      },
    },
    { symbol: 'TSLA', new_signal: false, skipped: 'data quality: stale data' },
  ],
}
const signals: Signal[] = [
  { id: 1, uid: 'u', strategy_id: 'momentum', symbol: 'AAPL', timeframe: '5Min', bar_start: '2026-12-18T15:55:00Z',
    generated_at: '2026-12-18T16:00:00Z', action: 'ENTER_LONG', score: 0.7, price: 250, status: 'new' },
]

afterEach(() => vi.unstubAllGlobals())

describe('ScannerPanel', () => {
  it('renders scan rows, reasons and recent signals', async () => {
    vi.stubGlobal('fetch', vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.includes('/signals') ? { signals } : { scan }), { status: 200 })),
    ))
    render(<ScannerPanel />)
    expect(await screen.findByText('Live')).toBeInTheDocument()
    expect(screen.getByText('61.2')).toBeInTheDocument()
    expect(screen.getByText('fails: relative volume')).toBeInTheDocument()
    expect(screen.getByText('data quality: stale data')).toBeInTheDocument()
    expect(await screen.findByText('New')).toBeInTheDocument()
    expect(screen.getAllByText('Enter long').length).toBe(2)
  })

  it('explains when no scan has run', async () => {
    vi.stubGlobal('fetch', vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.includes('/signals') ? { signals: [] } : { scan: null }), { status: 200 })),
    ))
    render(<ScannerPanel />)
    expect(await screen.findByText(/No scan yet/)).toBeInTheDocument()
    expect(await screen.findByText('No signals recorded yet.')).toBeInTheDocument()
  })
})

describe('ScannerPanel with two strategies', () => {
  it('shows a strategy column and tags signals', async () => {
    const two: ScanResult = {
      ...scan,
      strategies: [{ id: 'momentum', params_hash: 'a' }, { id: 'orb', params_hash: 'b' }],
      symbols: [
        { ...scan.symbols[0], strategy_id: 'momentum' },
        { ...scan.symbols[0], strategy_id: 'orb' },
      ],
    }
    const sigs: Signal[] = [{ ...signals[0], strategy_id: 'orb' }]
    vi.stubGlobal('fetch', vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.includes('/signals') ? { signals: sigs } : { scan: two }), { status: 200 })),
    ))
    render(<ScannerPanel />)
    expect(await screen.findByText('Intraday momentum + Opening-range breakout on stored bars', { exact: false })).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Strategy' })).toBeInTheDocument()
    expect(await screen.findAllByText('ORB')).toHaveLength(2)
    expect(screen.getByTitle('Intraday momentum')).toHaveTextContent('Momentum')
  })
})
