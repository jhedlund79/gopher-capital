import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { HealthPanel } from './HealthPanel'

const healthy = {
  status: 'ok',
  version: 'test',
  time: '2026-12-20T12:00:00Z',
  database: 'ok',
  schema_version: 1,
  trading_mode: 'simulation',
  live_trading_enabled: false,
}

afterEach(() => vi.unstubAllGlobals())

describe('HealthPanel', () => {
  it('shows backend and database status', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(healthy), { status: 200 })))
    render(<HealthPanel />)
    expect(await screen.findByText('Healthy')).toBeInTheDocument()
    expect(screen.getByText('Connected (schema v1)')).toBeInTheDocument()
    expect(screen.getByText('Disabled')).toBeInTheDocument()
    expect(fetch).toHaveBeenCalledWith('/api/v1/health', expect.anything())
  })

  it('shows degraded state from a 503', async () => {
    const body = { ...healthy, status: 'degraded', database: 'error' }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status: 503 })))
    render(<HealthPanel />)
    expect(await screen.findByText('Degraded')).toBeInTheDocument()
    expect(screen.getByText('Error')).toBeInTheDocument()
  })

  it('shows an error when the backend is unreachable', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('connection refused')))
    render(<HealthPanel />)
    expect(await screen.findByRole('alert')).toHaveTextContent('connection refused')
  })
})
