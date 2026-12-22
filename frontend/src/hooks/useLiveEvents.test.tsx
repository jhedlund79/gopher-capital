import '@testing-library/jest-dom/vitest'
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { LiveIndicator } from '@/components/LiveIndicator'
import { TooltipProvider } from '@/components/ui/tooltip'
import { backoffMs, LiveEventsProvider, STALE_MS } from '@/hooks/useLiveEvents'
import { LIVE_DEBOUNCE_MS, usePolling } from '@/hooks/usePolling'

/** Minimal EventSource stand-in driven by the test. */
class FakeEventSource {
  static all: FakeEventSource[] = []
  url: string
  closed = false
  onerror: (() => void) | null = null
  private handlers = new Map<string, ((m: MessageEvent<string>) => void)[]>()
  constructor(url: string) {
    this.url = url
    FakeEventSource.all.push(this)
  }
  addEventListener(type: string, fn: (m: MessageEvent<string>) => void) {
    this.handlers.set(type, [...(this.handlers.get(type) ?? []), fn])
  }
  close() {
    this.closed = true
  }
  emit(type: string, data: unknown = {}) {
    const m = new MessageEvent<string>(type, { data: JSON.stringify({ time: '2026-12-21T17:00:00Z', data }) })
    this.handlers.get(type)?.forEach((fn) => fn(m))
  }
  static last() {
    return FakeEventSource.all[FakeEventSource.all.length - 1]
  }
}

function Probe({ load }: { load: (s: AbortSignal) => Promise<number> }) {
  const st = usePolling(load, 60_000, ['fill'])
  return <span data-testid="probe">{st.kind}</span>
}

function setup(load = vi.fn(() => Promise.resolve(1))) {
  render(
    <LiveEventsProvider url="/stream">
      <TooltipProvider>
        <LiveIndicator />
        <Probe load={load} />
      </TooltipProvider>
    </LiveEventsProvider>,
  )
  return load
}

beforeEach(() => {
  vi.useFakeTimers()
  FakeEventSource.all = []
  vi.stubGlobal('EventSource', FakeEventSource)
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const indicator = () => screen.getByTestId('live-indicator')

describe('live events', () => {
  it('goes live on hello and refreshes polled data on matching events only', async () => {
    const load = setup()
    expect(indicator()).toHaveAttribute('data-status', 'connecting')
    expect(load).toHaveBeenCalledTimes(1)
    act(() => FakeEventSource.last().emit('hello'))
    expect(indicator()).toHaveAttribute('data-status', 'live')
    expect(indicator()).toHaveTextContent('Streaming')

    act(() => FakeEventSource.last().emit('signal')) // not in refreshOn
    await act(() => vi.advanceTimersByTimeAsync(LIVE_DEBOUNCE_MS + 10))
    expect(load).toHaveBeenCalledTimes(1)

    act(() => {
      FakeEventSource.last().emit('fill', { symbol: 'AAPL' })
      FakeEventSource.last().emit('fill', { symbol: 'MSFT' })
    })
    await act(() => vi.advanceTimersByTimeAsync(LIVE_DEBOUNCE_MS + 10))
    expect(load).toHaveBeenCalledTimes(2) // burst coalesced into one refresh
  })

  it('falls back to polling on error, reconnects with backoff and resyncs', async () => {
    const load = setup()
    const first = FakeEventSource.last()
    act(() => first.emit('hello'))
    act(() => first.onerror?.())
    expect(first.closed).toBe(true)
    expect(indicator()).toHaveAttribute('data-status', 'offline')
    expect(indicator()).toHaveTextContent('Polling')

    await act(() => vi.advanceTimersByTimeAsync(backoffMs(0) - 10))
    expect(FakeEventSource.all).toHaveLength(1)
    await act(() => vi.advanceTimersByTimeAsync(20))
    expect(FakeEventSource.all).toHaveLength(2)

    act(() => FakeEventSource.last().emit('hello'))
    expect(indicator()).toHaveAttribute('data-status', 'live')
    await act(() => vi.advanceTimersByTimeAsync(LIVE_DEBOUNCE_MS + 10))
    expect(load).toHaveBeenCalledTimes(2) // reconnect = resync = refresh everything
  })

  it('reconnects when the stream goes silent', async () => {
    setup()
    act(() => FakeEventSource.last().emit('hello'))
    await act(() => vi.advanceTimersByTimeAsync(STALE_MS - 6_000))
    act(() => FakeEventSource.last().emit('heartbeat'))
    await act(() => vi.advanceTimersByTimeAsync(STALE_MS - 6_000))
    expect(FakeEventSource.all).toHaveLength(1) // heartbeats keep it alive
    await act(() => vi.advanceTimersByTimeAsync(12_000))
    expect(FakeEventSource.all[0].closed).toBe(true)
    expect(indicator()).toHaveAttribute('data-status', 'offline')
  })

  it('caps the backoff', () => {
    expect(backoffMs(0)).toBe(1000)
    expect(backoffMs(3)).toBe(8000)
    expect(backoffMs(20)).toBe(30_000)
  })

  it('hides the indicator when EventSource is unavailable', () => {
    vi.stubGlobal('EventSource', undefined)
    setup()
    expect(screen.queryByTestId('live-indicator')).toBeNull()
    expect(screen.getByTestId('probe')).toBeInTheDocument()
  })
})
