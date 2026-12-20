import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { probeServer, ServerGate } from './ServerStatus'

afterEach(() => vi.unstubAllGlobals())

const health = (status: number, body: unknown = { status: 'ok' }) =>
  vi.fn().mockResolvedValue(new Response(typeof body === 'string' ? body : JSON.stringify(body), { status }))

describe('ServerGate', () => {
  it('shows the page while the server answers', async () => {
    vi.stubGlobal('fetch', health(200))
    render(<ServerGate><p>page body</p></ServerGate>)
    expect(screen.getByText('page body')).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 0))
    expect(screen.queryByText('Server unreachable')).not.toBeInTheDocument()
  })

  it('replaces the page with a clear state when the server never answered', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))
    render(<ServerGate><p>page body</p></ServerGate>)
    expect(await screen.findByTestId('server-unreachable')).toBeInTheDocument()
    expect(screen.queryByText('page body')).not.toBeInTheDocument()
    expect(screen.getByText('make dev')).toBeInTheDocument()
  })

  it('treats a degraded (503) server as reachable and a proxy error page as down', async () => {
    vi.stubGlobal('fetch', health(503, { status: 'degraded' }))
    expect(await probeServer()).toBe(true)
    vi.stubGlobal('fetch', health(502, 'Bad Gateway'))
    expect(await probeServer()).toBe(false)
    vi.stubGlobal('fetch', health(500, ''))
    expect(await probeServer()).toBe(false)
  })
})
