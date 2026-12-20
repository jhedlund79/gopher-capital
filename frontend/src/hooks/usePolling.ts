import { useEffect, useState } from 'react'

export type PollState<T> =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; data: T }

/** Calls load immediately and then every pollMs, aborting on unmount. */
export function usePolling<T>(load: (signal: AbortSignal) => Promise<T>, pollMs: number): PollState<T> {
  const [state, setState] = useState<PollState<T>>({ kind: 'loading' })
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
    return () => {
      ctrl.abort()
      clearInterval(id)
    }
  }, [load, pollMs])
  return state
}
