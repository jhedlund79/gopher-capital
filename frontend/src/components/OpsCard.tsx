import { Activity, CheckCircle2, CircleAlert, Gauge, Smartphone } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { ago } from '@/lib/format'
import { getCalibration, getOps } from '@/services/safeguards'
import type { Calibration, OpsView } from '@/types/safeguards'

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

const checkLabels: Record<string, string> = {
  clock: 'Clock',
  disk: 'Disk space',
  sleep: 'Mac sleep',
  power_restart: 'Restart after power loss',
  slept: 'Recent sleep',
  fill_calibration: 'Fill calibration',
  backups: 'Backups',
  trade_stream: 'Order updates stream',
  api: 'API errors and latency',
  ollama: 'Local AI (Ollama)',
}

function Row({ ok, title, detail, critical }: { ok: boolean; title: string; detail: string; critical?: boolean }) {
  return (
    <li className="flex items-start gap-3 py-2">
      {ok ? (
        <CheckCircle2 className="text-positive mt-0.5 size-4 shrink-0" />
      ) : (
        <CircleAlert className={`mt-0.5 size-4 shrink-0 ${critical ? 'text-negative' : 'text-warning'}`} />
      )}
      <div className="min-w-0 space-y-0.5">
        <p className="text-sm font-medium">
          {title}
          {!ok && critical && <span className="text-negative ml-2 text-xs font-semibold uppercase">critical</span>}
        </p>
        <p className="text-muted-foreground text-xs">{detail}</p>
      </div>
    </li>
  )
}

const bps = (v: number) => `${v.toFixed(1)} bps`

/** Paper fills measured against the simulator's assumptions; nothing until loaded. */
export function CalibrationPanel() {
  const [c, setCal] = useState<Calibration | null>(null)
  useEffect(() => {
    const load = () => void getCalibration().then(setCal, () => setCal(null))
    load()
    const t = setInterval(load, 30_000)
    return () => clearInterval(t)
  }, [])
  if (!c) return null
  const label = c.status === 'ok' ? 'Matches' : c.status === 'optimistic' ? 'Too optimistic' : 'Collecting'
  return (
    <div className="space-y-3" data-testid="calibration">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="flex items-center gap-2 text-sm font-medium"><Gauge className="size-4" /> Paper vs simulator fills</h3>
        <Badge variant={c.status === 'optimistic' ? 'warning' : c.status === 'ok' ? 'success' : 'outline'}>{label}</Badge>
        <span className="text-muted-foreground text-xs">
          {c.all.n} of {c.min_samples} fills measured · last 90 days
        </span>
      </div>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <div>
          <p className="text-muted-foreground text-xs">Assumed slippage</p>
          <p className="font-medium tabular-nums">{bps(c.configured_bps)}</p>
          <p className="text-muted-foreground text-xs">SIM_SLIPPAGE_BPS</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Real median / p75</p>
          <p className="font-medium tabular-nums">{c.all.n ? `${bps(c.all.median_bps)} / ${bps(c.all.p75_bps)}` : '—'}</p>
          <p className="text-muted-foreground text-xs">vs the quote at submit</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Quoted spread</p>
          <p className="font-medium tabular-nums">{c.all.n ? bps(c.all.spread_bps) : '—'}</p>
          <p className="text-muted-foreground text-xs">median</p>
        </div>
        <div>
          <p className="text-muted-foreground text-xs">Backtests use</p>
          <p className="font-medium tabular-nums">{bps(c.effective_bps)}</p>
          <p className="text-muted-foreground text-xs">{c.auto ? 'auto: raised to real fills, never lowered' : 'SIM_SLIPPAGE_AUTO off'}</p>
        </div>
      </div>
      <p className="text-muted-foreground text-xs">{c.message}</p>
    </div>
  )
}

/** Unattended-operation health and the phone kill switch. */
export function OpsCard() {
  const [ops, setOps] = useState<OpsView | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const load = () => getOps().then((v) => (setOps(v), setError('')), (e: unknown) => setError(errText(e)))
    load()
    const t = setInterval(load, 30_000)
    return () => clearInterval(t)
  }, [])
  if (!ops) return error ? <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert> : <Skeleton className="h-72 w-full" />
  const hb = ops.heartbeat
  const rk = ops.remote_kill
  const checks = ops.checks ?? []
  return (
    <Card data-testid="ops-card">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Activity className="size-4" /> Unattended operation</CardTitle>
        <CardDescription>
          What keeps the app safe while nobody is watching: an outside heartbeat, a kill switch on your phone, and checks that this Mac stays awake and on time.
        </CardDescription>
        <CardAction>
          <Badge variant={ops.healthy ? 'success' : 'danger'} data-testid="ops-health">{ops.healthy ? 'Healthy' : 'Unhealthy'}</Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-6">
        {!ops.healthy && (ops.problems ?? []).length > 0 && (
          <Alert variant="destructive">
            <AlertDescription>
              <ul className="list-disc space-y-0.5 pl-4">
                {(ops.problems ?? []).map((p) => <li key={p}>{p}</li>)}
              </ul>
            </AlertDescription>
          </Alert>
        )}
        <ul className="divide-y">
          <Row ok={hb.enabled && hb.last_ok} title="Heartbeat"
            detail={hb.enabled
              ? `${hb.summary || 'Pinging'} every ${hb.interval_seconds}s · last ping ${ago(hb.last_ping)}${hb.error ? ` · ${hb.error}` : ''}`
              : 'Off. Set HEARTBEAT_URL (e.g. a healthchecks.io check) so you are told when the app or this Mac stops.'} />
          <Row ok={rk.enabled && rk.connected} title="Phone kill switch"
            detail={rk.enabled
              ? `${rk.connected ? 'Listening' : 'Not connected'} on ntfy${rk.last_command ? ` · last command ${ago(rk.last_command)}` : ''}${rk.error ? ` · ${rk.error}` : ''}. Send "kill <secret>" or "flatten <secret>".`
              : 'Off. Set REMOTE_KILL_TOPIC and REMOTE_KILL_SECRET to stop trading from your phone.'} />
          {ops.api && !checks.some((c) => c.name === 'api') && (
            <Row ok={ops.api.recent_errors === 0} title="API errors and latency"
              detail={`${ops.api.requests} requests since ${ago(ops.api.since)} · ${ops.api.server_errors} server errors · p50 ${ops.api.p50_ms.toFixed(0)} ms, p95 ${ops.api.p95_ms.toFixed(0)} ms`} />
          )}
          {(ops.splits ?? []).length > 0 && (
            <Row ok title="Stock splits"
              detail={(ops.splits ?? []).map((s) => `${s.symbol} ${s.new_rate}-for-${s.old_rate}${s.reverse ? ' (reverse)' : ''} on ${s.ex_date}`).join(' · ') + '. New entries wait 5 days after a split.'} />
          )}
          {checks.map((c) => (
            <Row key={c.name} ok={c.ok} critical={c.critical} title={checkLabels[c.name] ?? c.name} detail={c.detail} />
          ))}
        </ul>
      </CardContent>
      <CardFooter className="text-muted-foreground flex items-center gap-2 border-t pt-4 text-xs">
        <Smartphone className="size-3.5" /> Self-check every 5 minutes{ops.checked_at ? `, last ${ago(ops.checked_at)}` : ''}. Run <code className="font-mono">make mac-setup</code> to fix sleep and power settings. See docs/runbook.md.
      </CardFooter>
    </Card>
  )
}
