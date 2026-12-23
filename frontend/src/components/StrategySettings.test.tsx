import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { StrategyInfo } from '@/types/api'
import { StrategySettings } from './StrategySettings'

const momentum: StrategyInfo = {
  id: 'momentum', name: 'Intraday momentum', description: 'Momentum.', version: 1, active: true, enabled: true,
  params: { ema_fast: 9 }, defaults: { ema_fast: 9 }, params_hash: 'aaaa1111',
}
const orb: StrategyInfo = {
  id: 'orb', name: 'Opening-range breakout', description: 'ORB.', version: 1, active: false, enabled: false,
  params: { range_minutes: 15, stop_mode: 'range', volume_confirm: true }, defaults: { range_minutes: 15, stop_mode: 'range', volume_confirm: true },
  params_hash: 'bbbb2222',
}

afterEach(() => vi.unstubAllGlobals())

describe('StrategySettings', () => {
  it('says that a retired strategy can never use real money', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify({ strategies: [{ ...momentum, retired: 'Retired on 2026-12-23.' }, orb] }), { status: 200 }))))
    render(<StrategySettings token={{ kind: 'auto', token: 't0k' }} />)
    expect(await screen.findAllByText('Retired')).toHaveLength(1)
    expect(screen.getByText(/Retired on 2026-12-23\. .*never use real money/)).toBeInTheDocument()
  })

  it('enables a second strategy and keeps the last one on', async () => {
    let state = [momentum, orb]
    const calls: { method: string; url: string; body?: string }[] = []
    vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url, body: init?.body as string | undefined })
      if (init?.method === 'PUT' && url.endsWith('/strategies/orb/enabled')) {
        state = [momentum, { ...orb, enabled: true, active: true }]
        return Promise.resolve(new Response(JSON.stringify(state[1]), { status: 200 }))
      }
      return Promise.resolve(new Response(JSON.stringify({ strategies: state }), { status: 200 }))
    }))
    render(<StrategySettings token={{ kind: 'auto', token: 't0k' }} />)
    expect(await screen.findByText('1 of 2 enabled.', { exact: false })).toBeInTheDocument()
    // The only enabled strategy cannot be switched off.
    expect(screen.getByRole('switch', { name: 'Enable Intraday momentum' })).toBeDisabled()
    // String parameters get a select, not a number box.
    expect(screen.getByRole('combobox', { name: 'Stop mode' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('switch', { name: 'Enable Opening-range breakout' }))
    await waitFor(() => expect(screen.getByText('2 of 2 enabled.', { exact: false })).toBeInTheDocument())
    const put = calls.find((c) => c.method === 'PUT')
    expect(put?.body).toBe('{"enabled":true}')
    expect(screen.getByRole('switch', { name: 'Enable Intraday momentum' })).not.toBeDisabled()
  })
})
