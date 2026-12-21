import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { EVENTS_URL } from '@/services/api'
import type { LiveEvent, LiveEventType } from '@/types/api'

/**
 * Live updates over server-sent events. The stream only says *what*
 * changed; components refresh their regular polled endpoints when a
 * relevant event arrives (see usePolling). Polling keeps running as the
 * fallback, so a dropped stream only makes the dashboard slower, never
 * stale.
 */
export type LiveStatus = 'connecting' | 'live' | 'offline' | 'unsupported'

type Listener = (ev: LiveEvent) => void

interface LiveContextValue {
  status: LiveStatus
  lastEventAt: number | null
  subscribe: (l: Listener) => () => void
  /** Delivers an event to local listeners only (e.g. after this tab changed settings). */
  publish: (ev: LiveEvent) => void
}

const noop = () => () => {}
const LiveContext = createContext<LiveContextValue>({ status: 'unsupported', lastEventAt: null, subscribe: noop, publish: () => {} })

/** Event types the server sends (besides hello, heartbeat and resync). */
export const LIVE_EVENT_TYPES: readonly LiveEventType[] = [
  'market.sync', 'signal', 'fill', 'trade.closed', 'risk', 'session', 'alert', 'settings.changed', 'ai.shadow',
]

/** No message (not even a heartbeat) for this long means the stream is dead. */
export const STALE_MS = 45_000
const MAX_BACKOFF_MS = 30_000

export function backoffMs(attempt: number): number {
  return Math.min(MAX_BACKOFF_MS, 1000 * 2 ** attempt)
}

function parse(type: LiveEventType, m: MessageEvent<string>): LiveEvent {
  try {
    const body = JSON.parse(m.data) as { time?: string; data?: Record<string, unknown> }
    return { type, id: m.lastEventId ? Number(m.lastEventId) : undefined, time: body.time, data: body.data }
  } catch {
    return { type }
  }
}

export function LiveEventsProvider({ children, url = EVENTS_URL }: { children: ReactNode; url?: string }) {
  const listeners = useRef(new Set<Listener>())
  const [status, setStatus] = useState<LiveStatus>(() => (typeof EventSource === 'undefined' ? 'unsupported' : 'connecting'))
  const [lastEventAt, setLastEventAt] = useState<number | null>(null)

  useEffect(() => {
    if (typeof EventSource === 'undefined') return
    let es: EventSource | null = null
    let attempt = 0
    let retryTimer: ReturnType<typeof setTimeout> | undefined
    let lastMsg = Date.now()
    let connectedBefore = false
    let disposed = false

    const emit = (ev: LiveEvent) => {
      setLastEventAt(Date.now())
      listeners.current.forEach((l) => l(ev))
    }
    const drop = () => {
      es?.close()
      es = null
    }
    const schedule = (delay: number) => {
      clearTimeout(retryTimer)
      retryTimer = setTimeout(connect, delay)
    }
    const fail = () => {
      drop()
      if (disposed) return
      setStatus('offline')
      schedule(backoffMs(attempt++))
    }
    function connect() {
      if (disposed) return
      drop()
      lastMsg = Date.now()
      const src = new EventSource(url)
      es = src
      const touch = () => {
        lastMsg = Date.now()
      }
      src.addEventListener('hello', () => {
        touch()
        attempt = 0
        setStatus('live')
        // Anything may have changed while we were away.
        if (connectedBefore) emit({ type: 'resync' })
        connectedBefore = true
      })
      src.addEventListener('heartbeat', touch)
      src.addEventListener('resync', () => (touch(), emit({ type: 'resync' })))
      for (const t of LIVE_EVENT_TYPES) {
        src.addEventListener(t, (m) => (touch(), emit(parse(t, m as MessageEvent<string>))))
      }
      // EventSource retries some failures itself; we take over so the
      // backoff and the status are predictable.
      src.onerror = fail
    }
    const watchdog = setInterval(() => {
      if (es && Date.now() - lastMsg > STALE_MS) fail()
    }, 5_000)
    const reconnectNow = () => {
      if (!es && !disposed && document.visibilityState !== 'hidden') {
        attempt = 0
        schedule(0)
      }
    }
    window.addEventListener('online', reconnectNow)
    document.addEventListener('visibilitychange', reconnectNow)
    connect()
    return () => {
      disposed = true
      clearTimeout(retryTimer)
      clearInterval(watchdog)
      window.removeEventListener('online', reconnectNow)
      document.removeEventListener('visibilitychange', reconnectNow)
      drop()
    }
  }, [url])

  const subscribe = useCallback((l: Listener) => {
    listeners.current.add(l)
    return () => {
      listeners.current.delete(l)
    }
  }, [])
  // Local events refresh the same views as server events, so a change made in
  // this tab shows everywhere at once even when the stream is offline.
  const publish = useCallback((ev: LiveEvent) => listeners.current.forEach((l) => l(ev)), [])
  const value = useMemo<LiveContextValue>(() => ({ status, lastEventAt, subscribe, publish }), [status, lastEventAt, subscribe, publish])
  return <LiveContext.Provider value={value}>{children}</LiveContext.Provider>
}

/** Connection status and the time of the last event. */
export function useLiveStatus(): { status: LiveStatus; lastEventAt: number | null } {
  const { status, lastEventAt } = useContext(LiveContext)
  return { status, lastEventAt }
}

/** The stable subscribe function (for hooks that manage their own effects). */
export function useLiveSubscribe(): LiveContextValue['subscribe'] {
  return useContext(LiveContext).subscribe
}

/** Broadcasts an event to this tab's listeners (not sent to the server). */
export function useLivePublish(): LiveContextValue['publish'] {
  return useContext(LiveContext).publish
}

/** Calls cb for live events of the given types ('resync' always included). */
export function useLiveEvent(types: readonly LiveEventType[], cb: (ev: LiveEvent) => void) {
  const subscribe = useLiveSubscribe()
  const cbRef = useRef(cb)
  useEffect(() => {
    cbRef.current = cb
  })
  const key = types.join(',')
  useEffect(() => {
    const wanted = new Set(key.split(','))
    return subscribe((ev) => {
      if (ev.type === 'resync' || wanted.has(ev.type)) cbRef.current(ev)
    })
  }, [subscribe, key])
}
