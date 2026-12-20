import { useEffect, useState } from 'react'
import { getHealth } from '../services/api'
import type { Health } from '../types/api'

type State =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; health: Health }

export function HealthPanel({ pollMs = 10_000 }: { pollMs?: number }) {
  const [state, setState] = useState<State>({ kind: 'loading' })

  useEffect(() => {
    const ctrl = new AbortController()
    const load = () =>
      getHealth(ctrl.signal)
        .then((health) => setState({ kind: 'ready', health }))
        .catch((err: unknown) => {
          if (ctrl.signal.aborted) return
          setState({ kind: 'error', message: err instanceof Error ? err.message : String(err) })
        })
    load()
    const id = setInterval(load, pollMs)
    return () => {
      ctrl.abort()
      clearInterval(id)
    }
  }, [pollMs])

  if (state.kind === 'loading') return <p className="text-slate-400">Checking backend…</p>
  if (state.kind === 'error')
    return (
      <p role="alert" className="text-red-400">
        Backend unreachable: {state.message}
      </p>
    )

  const h = state.health
  const ok = h.status === 'ok'
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
      <dt className="text-slate-400">Backend</dt>
      <dd className={ok ? 'text-emerald-400' : 'text-amber-400'}>{ok ? 'Healthy' : 'Degraded'}</dd>
      <dt className="text-slate-400">Database</dt>
      <dd>{h.database === 'ok' ? `Connected (schema v${h.schema_version})` : 'Error'}</dd>
      <dt className="text-slate-400">Trading mode</dt>
      <dd>{h.trading_mode}</dd>
      <dt className="text-slate-400">Live trading</dt>
      <dd>{h.live_trading_enabled ? 'ENABLED' : 'Disabled'}</dd>
      <dt className="text-slate-400">Version</dt>
      <dd>{h.version}</dd>
    </dl>
  )
}
