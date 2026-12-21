import { Loader2, OctagonX, RefreshCw, Save, ShieldCheck, ShieldOff, TriangleAlert } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { ago, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { clearReconcileHalt, getSafeguards, getStops, reconcileNow, saveSafeguardConfig, setKillSwitch } from '@/services/safeguards'
import type { SafeguardConfig, SafeguardsView, StopsView } from '@/types/safeguards'

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

/** Loads the safeguards view and refreshes it every 15 s. */
export function useSafeguards(): [SafeguardsView | null, string, () => void, (v: SafeguardsView) => void] {
  const [view, setView] = useState<SafeguardsView | null>(null)
  const [error, setError] = useState('')
  const reload = useCallback(() => {
    getSafeguards().then(
      (v) => {
        setView(v)
        setError('')
      },
      (e: unknown) => setError(errText(e)),
    )
  }, [])
  useEffect(() => {
    reload()
    const t = setInterval(reload, 15_000)
    return () => clearInterval(t)
  }, [reload])
  return [view, error, reload, setView]
}

export const brokerLabel = (b: string) => (b === 'alpaca_live' ? 'Alpaca LIVE' : b === 'alpaca_paper' ? 'Alpaca paper' : 'Simulator')

/** The global kill switch: engage (optionally flattening) or release. */
export function KillSwitchPanel({ view, token, onChange }: { view: SafeguardsView; token: TokenState; onChange: () => void }) {
  const k = view.kill_switch
  const [reason, setReason] = useState('')
  const [flatten, setFlatten] = useState(view.config.flatten_on_kill)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [open, setOpen] = useState(false)
  const t = tokenOf(token)

  const act = async (engaged: boolean) => {
    setBusy(true)
    setError('')
    try {
      await setKillSwitch(engaged, t, engaged ? { reason: reason.trim() || 'engaged from the dashboard', flatten } : {})
      rememberManualToken(token)
      setOpen(false)
      setReason('')
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
      onChange()
    }
  }

  return (
    <div className="space-y-3" data-testid="kill-switch">
      <div
        className={`flex flex-wrap items-center gap-4 rounded-lg border p-4 ${k.engaged ? 'border-destructive border-2 bg-muted' : ''}`}
      >
        <div className={`flex size-10 shrink-0 items-center justify-center rounded-full border ${k.engaged ? 'border-destructive' : ''}`}>
          {k.engaged ? <OctagonX className="text-destructive size-5" /> : <ShieldCheck className="text-muted-foreground size-5" />}
        </div>
        <div className="min-w-0 flex-1 space-y-0.5">
          <p className="font-medium">
            Kill switch {k.engaged ? <span className="text-destructive font-semibold uppercase">engaged</span> : 'off'}
          </p>
          <p className="text-muted-foreground text-sm">
            {k.engaged
              ? `${k.reason ?? 'No reason given'} · ${k.source ?? 'api'} · ${ago(k.at)}${k.flattened ? ' · positions closed' : ''}. All new entries are blocked.`
              : `New entries allowed.${k.at ? ` Last released ${ago(k.at)}.` : ''}`}
          </p>
        </div>
        {k.engaged ? (
          <Button variant="outline" disabled={!t || busy} onClick={() => act(false)}>
            {busy ? <Loader2 className="animate-spin" /> : <ShieldOff />} Release
          </Button>
        ) : (
          <Dialog open={open} onOpenChange={setOpen}>
            <DialogTrigger asChild>
              <Button variant="destructive" disabled={!t || busy}>
                <OctagonX /> Engage kill switch
              </Button>
            </DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Engage the kill switch?</DialogTitle>
                <DialogDescription>
                  Every new entry is blocked until you release it, across restarts. Stops, targets and end-of-day exits keep working.
                </DialogDescription>
              </DialogHeader>
              <div className="space-y-4">
                <div className="space-y-1.5">
                  <Label htmlFor="ks-reason">Reason</Label>
                  <Input id="ks-reason" placeholder="e.g. unexpected fills" value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} />
                </div>
                <div className="flex items-start justify-between gap-4">
                  <div className="space-y-0.5">
                    <Label htmlFor="ks-flatten">Also close every position</Label>
                    <p className="text-muted-foreground text-xs">Cancels open orders and sells at market through the active broker; the session is paused.</p>
                  </div>
                  <Switch id="ks-flatten" checked={flatten} onCheckedChange={setFlatten} />
                </div>
              </div>
              <DialogFooter>
                <DialogClose asChild>
                  <Button variant="outline">Cancel</Button>
                </DialogClose>
                <Button variant="destructive" disabled={busy} onClick={() => act(true)}>
                  {busy ? <Loader2 className="animate-spin" /> : <OctagonX />} Engage
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        )}
      </div>
      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      <p className="text-muted-foreground text-xs">
        From a terminal: <code className="font-mono">make kill-switch REASON="…"</code> (add <code className="font-mono">FLATTEN=1</code> to close
        positions), <code className="font-mono">make kill-switch-release</code>. Works even when the server is down.
      </p>
    </div>
  )
}

function Stat({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="space-y-0.5">
      <p className="text-muted-foreground text-xs">{label}</p>
      <p className="font-medium tabular-nums">{value}</p>
      {hint && <p className="text-muted-foreground text-xs">{hint}</p>}
    </div>
  )
}

function Reconciliation({ view, token, onChange }: { view: SafeguardsView; token: TokenState; onChange: () => void }) {
  const r = view.reconciliation
  const [busy, setBusy] = useState<'' | 'check' | 'clear'>('')
  const [error, setError] = useState('')
  const t = tokenOf(token)
  const run = async (what: 'check' | 'clear') => {
    setBusy(what)
    setError('')
    try {
      await (what === 'check' ? reconcileNow(t) : clearReconcileHalt(t))
      rememberManualToken(token)
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy('')
      onChange()
    }
  }
  const state = r.halted ? 'Halted' : r.problems.length ? 'Mismatch' : r.checked_at ? 'Clean' : 'Not checked yet'
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="text-sm font-medium">Reconciliation</h3>
        <Badge variant={r.halted ? 'destructive' : 'outline'} data-testid="reconcile-state">
          {state}
        </Badge>
        <span className="text-muted-foreground text-xs">
          Local book vs {brokerLabel(r.broker || view.broker)} · checked {ago(r.checked_at)} · every minute
          {r.cash_drift_cents !== undefined && ` · cash drift ${usd(r.cash_drift_cents)}`}
        </span>
        <div className="ml-auto flex gap-2">
          <Button size="sm" variant="outline" disabled={!t || busy !== ''} onClick={() => run('check')}>
            {busy === 'check' ? <Loader2 className="animate-spin" /> : <RefreshCw />} Check now
          </Button>
          {r.halted && (
            <Button size="sm" disabled={!t || busy !== ''} onClick={() => run('clear')}>
              {busy === 'clear' ? <Loader2 className="animate-spin" /> : <ShieldCheck />} Clear halt
            </Button>
          )}
        </div>
      </div>
      {r.problems.length > 0 && (
        <Alert variant={r.halted ? 'destructive' : 'default'}>
          <TriangleAlert />
          <AlertTitle>{r.halted ? 'New entries halted: the book does not match the broker' : 'Mismatch seen once; halting if it persists'}</AlertTitle>
          <AlertDescription>
            <ul className="list-disc space-y-0.5 pl-4">
              {r.problems.slice(0, 6).map((p) => (
                <li key={p}>{p}</li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}
      {error && <p className="text-destructive text-sm">{error}</p>}
    </div>
  )
}

function BrokerAccount({ view }: { view: SafeguardsView }) {
  const a = view.account
  if (!a) {
    return (
      <Alert variant="destructive">
        <AlertTitle>Broker account unavailable</AlertTitle>
        <AlertDescription>{view.account_error ?? 'Not loaded'}. New entries are blocked until it can be read (fail closed).</AlertDescription>
      </Alert>
    )
  }
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="text-sm font-medium">Broker account</h3>
        <Badge variant="outline">{a.type === 'cash' ? 'Cash account' : `Margin ×${a.multiplier}`}</Badge>
        {a.broker_type && a.broker_type !== a.type && (
          <span className="text-muted-foreground text-xs" data-testid="broker-type-note">
            Alpaca account is {a.broker_type} ×{a.multiplier}; traded as cash (ACCOUNT_TYPE=cash)
          </span>
        )}
        {a.blocked && <Badge variant="destructive">{a.blocked_reason}</Badge>}
        <span className="text-muted-foreground text-xs">
          {a.source === 'alpaca_paper' ? 'Read from Alpaca paper' : 'Local ledger'} · {ago(a.fetched_at)}
        </span>
      </div>
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Buying power" value={usd(a.buying_power_cents)} />
        <Stat label="Settled cash" value={usd(a.settled_cash_cents)} />
        <Stat label="Unsettled (T+1)" value={usd(a.unsettled_proceeds_cents)} hint="Today's sale proceeds" />
        <Stat
          label="Day trades"
          value={a.day_trade.reported ? `${a.day_trade.count ?? 0} reported` : 'Not limited'}
          hint={a.day_trade.blocked ? 'Limit reached' : undefined}
        />
      </div>
      <p className="text-muted-foreground text-xs">{a.day_trade.note}</p>
    </div>
  )
}

function NumField({ id, label, help, value, onChange, step = 1 }: {
  id: string
  label: string
  help: string
  value: number
  onChange: (v: number) => void
  step?: number
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} type="number" inputMode="decimal" step={step} className="tabular-nums" value={Number.isNaN(value) ? '' : value}
        onChange={(e) => onChange(e.target.value === '' ? NaN : Number(e.target.value))} />
      <p className="text-muted-foreground text-xs">{help}</p>
    </div>
  )
}

function Limits({ view, token, onSaved }: { view: SafeguardsView; token: TokenState; onSaved: (v: SafeguardsView) => void }) {
  const [c, setC] = useState<SafeguardConfig>(view.config)
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState('')
  const t = tokenOf(token)
  const dirty = JSON.stringify(c) !== JSON.stringify(view.config)
  const set = (p: Partial<SafeguardConfig>) => (setC({ ...c, ...p }), setStatus(''))
  const save = async () => {
    setBusy(true)
    try {
      const v = await saveSafeguardConfig({ ...c, max_order_notional_cents: Math.round(c.max_order_notional_cents) }, t)
      rememberManualToken(token)
      onSaved(v)
      setStatus('Saved. Applies to the next entry.')
    } catch (e) {
      setStatus(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="space-y-4">
      <h3 className="text-sm font-medium">Pre-trade checks</h3>
      <div className="grid gap-4 sm:grid-cols-3">
        <NumField id="sg-notional" label="Max order notional ($)" help="Largest single entry order." step={10}
          value={c.max_order_notional_cents / 100} onChange={(v) => set({ max_order_notional_cents: v * 100 })} />
        <NumField id="sg-collar" label="Price collar (bps)" help="Reject entries priced this far from the quote midpoint."
          value={c.price_collar_bps} onChange={(v) => set({ price_collar_bps: v })} />
        <NumField id="sg-age" label="Max quote age (s)" help="Older quotes block entries."
          value={c.max_quote_age_seconds} onChange={(v) => set({ max_quote_age_seconds: v })} />
      </div>
      <h3 className="pt-2 text-sm font-medium">Account loss limits and order-rate breaker</h3>
      <div className="grid gap-4 sm:grid-cols-4">
        <NumField id="sg-weekly" label="Max weekly loss (%)" help="Of equity since Monday's open. Breach: kill switch + close all." step={0.5}
          value={c.max_weekly_loss_pct} onChange={(v) => set({ max_weekly_loss_pct: v })} />
        <NumField id="sg-dd" label="Max drawdown (%)" help="From the equity peak. Breach: kill switch + close all." step={0.5}
          value={c.max_drawdown_pct} onChange={(v) => set({ max_drawdown_pct: v })} />
        <NumField id="sg-rate" label="Max entries / minute" help="More means a runaway loop: kill switch, positions kept."
          value={c.max_entries_per_minute} onChange={(v) => set({ max_entries_per_minute: v })} />
        <NumField id="sg-day" label="Max orders / day" help="Entries and exits in this session today. More: kill switch, positions kept."
          value={c.max_orders_per_day} onChange={(v) => set({ max_orders_per_day: v })} />
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-0.5">
            <Label htmlFor="sg-settle">Cash-account settlement</Label>
            <p className="text-muted-foreground text-xs">Today's sale proceeds settle T+1 and cannot fund new buys (no free-riding).</p>
          </div>
          <Switch id="sg-settle" checked={c.enforce_settlement} onCheckedChange={(v) => set({ enforce_settlement: v })} />
        </div>
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-0.5">
            <Label htmlFor="sg-flatten">Close positions on kill switch</Label>
            <p className="text-muted-foreground text-xs">Default for the dashboard and API; the dialog can override it.</p>
          </div>
          <Switch id="sg-flatten" checked={c.flatten_on_kill} onCheckedChange={(v) => set({ flatten_on_kill: v })} />
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" onClick={save} disabled={!dirty || busy || !t}>
          {busy ? <Loader2 className="animate-spin" /> : <Save />} Save
        </Button>
        <span className="text-muted-foreground text-xs">{status}</span>
      </div>
    </div>
  )
}

const pct = (v: number) => `${v.toFixed(1)}%`

function LossLimits({ view }: { view: SafeguardsView }) {
  const l = view.loss_limits
  const c = view.config
  if (!l) return null
  return (
    <div className="space-y-3" data-testid="loss-limits">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="text-sm font-medium">Account loss limits</h3>
        <Badge variant={l.halted ? 'destructive' : 'outline'}>{l.halted ? 'Breached' : 'Within limits'}</Badge>
        <span className="text-muted-foreground text-xs">checked {ago(l.checked_at)} · every minute</span>
      </div>
      {l.halted && (
        <Alert variant="destructive">
          <TriangleAlert />
          <AlertTitle>Kill switch engaged by a loss limit</AlertTitle>
          <AlertDescription>{l.reason ?? 'Limit breached'}. Releasing the kill switch re-arms the limits from the current equity.</AlertDescription>
        </Alert>
      )}
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Weekly loss" value={pct(l.weekly_loss_pct)} hint={`limit ${pct(c.max_weekly_loss_pct)}`} />
        <Stat label="Drawdown from peak" value={pct(l.drawdown_pct)} hint={`limit ${pct(c.max_drawdown_pct)} · peak ${usd(l.peak_equity_cents)}`} />
        <Stat label="Entries last minute" value={String(l.entries_last_minute)} hint={`limit ${c.max_entries_per_minute}`} />
        <Stat label="Orders today" value={String(l.orders_today)} hint={`limit ${c.max_orders_per_day}`} />
      </div>
    </div>
  )
}

const shares = (micro: number) => (micro / 1e6).toLocaleString(undefined, { maximumFractionDigits: 6 })

/** Protective stop orders resting at Alpaca paper (D-044). */
function ProtectiveStops() {
  const [v, setV] = useState<StopsView | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const load = () => getStops().then((x) => (setV(x), setError('')), (e: unknown) => setError(errText(e)))
    load()
    const t = setInterval(load, 30_000)
    return () => clearInterval(t)
  }, [])
  return (
    <div className="space-y-3" data-testid="protective-stops">
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="text-sm font-medium">Broker-held stops</h3>
        {v && <Badge variant="outline">{v.enabled ? `${v.active.length} working` : 'Off'}</Badge>}
        <span className="text-muted-foreground text-xs">
          {v?.enabled
            ? 'A stop order rests at Alpaca for every open position, so a stop still fires if this Mac is down.'
            : 'Used with the Alpaca paper broker (on by default there; BROKER_PROTECTIVE_STOPS=false turns it off). The simulator checks stops itself.'}
        </span>
      </div>
      {error && <p className="text-destructive text-sm">{error}</p>}
      {v && v.active.length > 0 && (
        <div className="overflow-x-auto rounded-md border">
          <table className="w-full text-sm">
            <thead className="text-muted-foreground text-xs">
              <tr className="border-b">
                <th className="px-3 py-2 text-left font-medium">Symbol</th>
                <th className="px-3 py-2 text-right font-medium">Shares</th>
                <th className="px-3 py-2 text-right font-medium">Stop</th>
                <th className="px-3 py-2 text-left font-medium">Status</th>
                <th className="px-3 py-2 text-left font-medium">Updated</th>
              </tr>
            </thead>
            <tbody>
              {v.active.map((p) => (
                <tr key={p.client_id} className="border-b last:border-0">
                  <td className="px-3 py-2 font-mono">{p.symbol}</td>
                  <td className="px-3 py-2 text-right tabular-nums">{shares(p.qty)}</td>
                  <td className="px-3 py-2 text-right tabular-nums">{usd(p.stop_cents)}</td>
                  <td className="px-3 py-2">{p.broker_status || p.status}</td>
                  <td className="text-muted-foreground px-3 py-2">{ago(p.updated_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

/** Settings: kill switch, reconciliation, broker account and pre-trade checks. */
export function SafeguardsCard({ token }: { token: TokenState }) {
  const [view, error, reload, setView] = useSafeguards()
  if (!view) return error ? <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert> : <Skeleton className="h-96 w-full" />
  return (
    <Card data-testid="safeguards-card">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="size-4" /> Safeguards</CardTitle>
        <CardDescription>
          Checked before every entry, in addition to the risk limits. Any failure blocks the order; exits are never blocked.
        </CardDescription>
        <CardAction>
          <Badge variant="outline" className="font-mono text-[11px] tracking-wider">{brokerLabel(view.broker).toUpperCase()}</Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-6">
        <KillSwitchPanel view={view} token={token} onChange={reload} />
        <Separator />
        <Reconciliation view={view} token={token} onChange={reload} />
        <Separator />
        <LossLimits view={view} />
        <Separator />
        <BrokerAccount view={view} />
        <Separator />
        <ProtectiveStops />
        <Separator />
        <Limits key={JSON.stringify(view.config)} view={view} token={token} onSaved={setView} />
      </CardContent>
      <CardFooter className="text-muted-foreground border-t pt-4 text-xs">
        Every check fails closed: if the kill switch, reconciliation state or broker account cannot be read, entries are blocked.
      </CardFooter>
    </Card>
  )
}
