import { useEffect, useRef, useState } from 'react'

import { useLiveSubscribe } from '@/hooks/useLiveEvents'
import type { LiveEventType } from '@/types/api'

export type PollState<T> =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; data: T }

/** Live events that change trading data: most polled views refresh on them. */
export const DATA_EVENTS: readonly LiveEventType[] = ['signal', 'fill', 'trade.closed', 'risk', 'session', 'settings.changed']

/** Several events in a burst cause one refresh. */
export const LIVE_DEBOUNCE_MS = 300

/**
 * Calls load immediately and then every pollMs, aborting on unmount. When
 * the live event stream is connected, a matching event (refreshOn, or a
 * resync after a reconnect) also reloads right away; polling stays as the
 * fallback.
 */
export function usePolling<T>(
  load: (signal: AbortSignal) => Promise<T>,
  pollMs: number,
  refreshOn: readonly LiveEventType[] = DATA_EVENTS,
): PollState<T> {
  const [state, setState] = useState<PollState<T>>({ kind: 'loading' })
  const subscribe = useLiveSubscribe()
  const key = refreshOn.join(',')
  const keyRef = useRef(key)
  useEffect(() => {
    keyRef.current = key
  }, [key])
  useEffect(() => {
    const ctrl = new AbortController()
    const run = () =>
      load(ctrl.signal)
        .then((data) => setState({ kind: 'ready', data }))
        .catch((err: unknown) => {
          if (ctrl.signal.aborted) return
          setState({ kind: 'error', message: err instanceof Error ? err.message : String(err) })
        })
    run()
    const id = setInterval(run, pollMs)
    let pending: ReturnType<typeof setTimeout> | undefined
    const unsubscribe = subscribe((ev) => {
      if (ev.type !== 'resync' && !keyRef.current.split(',').includes(ev.type)) return
      if (pending === undefined) {
        pending = setTimeout(() => {
          pending = undefined
          run()
        }, LIVE_DEBOUNCE_MS)
      }
    })
    return () => {
      ctrl.abort()
      clearInterval(id)
      clearTimeout(pending)
      unsubscribe()
    }
  }, [load, pollMs, subscribe])
  return state
}
