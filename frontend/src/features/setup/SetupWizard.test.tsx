import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { closeSetup, SETUP_DISMISSED_KEY } from '@/lib/setup'
import { resetTokenCache } from '@/lib/token'
import type { SetupStatus } from '@/types/api'

import { resetSetupStatus } from './setupStatus'
import { fixFor, SetupCard, SetupLauncher, SetupWizard } from './SetupWizard'

const status = (over: Partial<SetupStatus> = {}): SetupStatus => ({
  complete: false, all_ok: false, checked_at: new Date().toISOString(),
  steps: [
    { id: 'api_token', title: 'API token', ok: true, required: true, message: 'API_TOKEN is set.' },
    { id: 'alpaca_keys', title: 'Alpaca paper keys', ok: false, required: true, message: 'ALPACA_API_KEY and ALPACA_SECRET_KEY are not set.' },
    { id: 'alerts', title: 'Alerts', ok: false, required: false, message: 'No alert channel is on.' },
  ],
  ...over,
})

function mockFetch(s: SetupStatus) {
  const f = vi.fn((url: string) => {
    if (url.endsWith('/setup/status')) return Promise.resolve(new Response(JSON.stringify(s)))
    if (url.endsWith('/ai/status')) return Promise.resolve(new Response(JSON.stringify({ model: 'qwen3:8b' })))
    if (url.endsWith('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ token: 't', configured: true })))
    return Promise.resolve(new Response('{}', { status: 404 }))
  })
  vi.stubGlobal('fetch', f)
  return f
}

beforeEach(() => {
  resetSetupStatus()
  resetTokenCache()
  localStorage.clear()
  act(() => closeSetup())
})
afterEach(() => vi.unstubAllGlobals())

describe('SetupWizard', () => {
  it('opens by itself while setup is incomplete and shows the first fix', async () => {
    mockFetch(status())
    render(<><SetupWizard /><SetupLauncher /></>)
    expect(await screen.findByText('Set up MicroTrader AI')).toBeInTheDocument()
    expect(screen.getByText('1 of 3 done')).toBeInTheDocument()
    expect(screen.getByText(/ALPACA_SECRET_KEY=your-paper-secret/)).toBeInTheDocument()
    expect(screen.getByText('Recommended')).toBeInTheDocument()
  })

  it('stays closed when dismissed, but the header launcher remains', async () => {
    localStorage.setItem(SETUP_DISMISSED_KEY, '1')
    mockFetch(status())
    render(<><SetupWizard /><SetupLauncher /></>)
    expect(await screen.findByTestId('setup-launcher')).toBeInTheDocument()
    expect(screen.queryByText('Set up MicroTrader AI')).not.toBeInTheDocument()
    fireEvent.click(screen.getByTestId('setup-launcher'))
    expect(await screen.findByText('Set up MicroTrader AI')).toBeInTheDocument()
  })

  it('shows a summary card and no launcher when complete', async () => {
    mockFetch(status({ complete: true, all_ok: true, steps: [{ id: 'api_token', title: 'API token', ok: true, required: true, message: 'ok' }] }))
    render(<><SetupCard /><SetupLauncher /></>)
    expect(await screen.findByText('1 of 1 checks pass.')).toBeInTheDocument()
    expect(screen.queryByTestId('setup-launcher')).not.toBeInTheDocument()
  })

  it('reports an unreachable server', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('Failed to fetch')))
    render(<SetupCard />)
    expect(await screen.findByText('Setup checks are unavailable.')).toBeInTheDocument()
  })

  it('gives exact commands for every step', () => {
    expect(fixFor('ai_model', 'llama3').commands).toEqual(['ollama pull llama3'])
    expect(fixFor('ollama', '').commands).toContain('brew install ollama')
    expect(fixFor('api_token', '').commands).toEqual(['make env-sync'])
    expect(fixFor('calendar', '').action).toBe('sync')
  })
})
