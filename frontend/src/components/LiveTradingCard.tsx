import { Loader2, Lock, LockOpen, ShieldAlert, ShieldOff, TriangleAlert } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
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
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ago, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { armLive, disarmLive, getLive } from '@/services/live'
import type { LiveView } from '@/types/live'

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

type Status = 'off' | 'dry_run' | 'disarmed' | 'armed'

export function liveStatus(v: LiveView): Status {
  if (!v.active) return 'off'
  if (v.dry_run) return 'dry_run'
  return v.state.armed ? 'armed' : 'disarmed'
}

const statusLabel: Record<Status, string> = { off: 'LOCKED', dry_run: 'DRY RUN', disarmed: 'DISARMED', armed: 'ARMED' }

function Stat({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="space-y-0.5">
      <p className="text-muted-foreground text-xs">{label}</p>
      <p className="font-medium tabular-nums">{value}</p>
      {hint && <p className="text-muted-foreground text-xs">{hint}</p>}
    </div>
  )
}

function ArmDialog({ view, token, onDone }: { view: LiveView; token: string; onDone: () => void }) {
  const [open, setOpen] = useState(false)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const matches = typed.trim().split(/\s+/).join(' ') === view.phrase
  const arm = async () => {
    setBusy(true)
    setError('')
    try {
      await armLive(typed, token)
      setOpen(false)
      setTyped('')
      onDone()
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) {
          setTyped('')
          setError('')
        }
      }}
    >
      <DialogTrigger asChild>
        <Button variant="destructive" disabled={!token || !view.can_arm} data-testid="live-arm">
          <LockOpen /> Arm live trading
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Arm real-money trading?</DialogTitle>
          <DialogDescription>
            The app will send real entry orders to your Alpaca live account, with at most {usd(view.max_capital_cents)} at risk. The kill switch, any
            loss limit or a reconciliation mismatch disarms it. Exits always keep working.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <Label htmlFor="live-phrase">
            Type <span className="font-mono font-semibold">{view.phrase}</span>
          </Label>
          <Input id="live-phrase" autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
        </div>
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline">Cancel</Button>
          </DialogClose>
          <Button variant="destructive" disabled={!matches || busy} onClick={arm} data-testid="live-arm-confirm">
            {busy ? <Loader2 className="animate-spin" /> : <ShieldAlert />} Arm with real money
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Settings: the real-money lock (D-057). Shows whether the live broker is
 * configured, dry run, arming, the capital cap and what blocks arming.
 * Enabling live mode is only possible in .env; arming needs the typed phrase. */
export function LiveTradingCard({ token }: { token: TokenState }) {
  const [v, setV] = useState<LiveView | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const t = tokenOf(token)
  const reload = useCallback(() => {
    getLive().then(
      (x) => {
        setV(x)
        setError('')
      },
      (e: unknown) => setError(errText(e)),
    )
  }, [])
  useEffect(() => {
    reload()
    const i = setInterval(reload, 15_000)
    return () => clearInterval(i)
  }, [reload])

  const disarm = async () => {
    setBusy(true)
    setError('')
    try {
      await disarmLive(t)
      rememberManualToken(token)
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
      reload()
    }
  }

  const s = v ? liveStatus(v) : 'off'
  const pct = v && v.exposure_cents !== undefined && v.max_capital_cents > 0 ? Math.min(100, (v.exposure_cents / v.max_capital_cents) * 100) : 0
  return (
    <Card data-testid="live-trading" className={s === 'armed' ? 'border-destructive border-2' : ''}>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {s === 'armed' ? <ShieldAlert className="text-destructive size-4" /> : <Lock className="size-4" />} Real-money trading
        </CardTitle>
        <CardDescription>
          Live mode is switched on only in <code className="font-mono">.env</code> (TRADING_MODE=live, LIVE_TRADING_ENABLED=true). Dry run logs orders
          without sending them. Real entries also need you to arm it here or with <code className="font-mono">make arm-live</code>.
        </CardDescription>
        <CardAction>
          <Badge variant={s === 'armed' ? 'destructive' : 'outline'} className="font-mono text-[11px] tracking-wider" data-testid="live-status">
            {statusLabel[s]}
          </Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {!v && !error && <Skeleton className="h-40 w-full" />}
        {v && (
          <>
            <div className="grid gap-4 sm:grid-cols-4">
              <Stat label="Account" value={v.active ? v.host : 'not configured'} />
              <Stat label="Capital cap" value={usd(v.max_capital_cents)} hint="LIVE_MAX_CAPITAL; changing it disarms" />
              <Stat
                label="At risk now"
                value={v.exposure_cents !== undefined ? usd(v.exposure_cents) : '—'}
                hint={v.exposure_error ? `unavailable: ${v.exposure_error}` : 'positions + open buys'}
              />
              <Stat
                label={v.state.armed ? 'Armed' : 'Last disarm'}
                value={v.state.armed ? ago(v.state.armed_at) : v.state.disarmed_at ? ago(v.state.disarmed_at) : 'never armed'}
                hint={v.state.armed ? `by ${v.state.armed_by ?? 'api'}` : v.state.disarm_reason}
              />
            </div>
            {v.active && <Progress value={pct} aria-label="capital at risk" />}
            {v.tripwires.length > 0 && (
              <Alert variant="destructive">
                <TriangleAlert />
                <AlertTitle>Stopped</AlertTitle>
                <AlertDescription>{v.tripwires.join(' · ')}</AlertDescription>
              </Alert>
            )}
            {!v.state.armed && v.blockers.length > 0 && (
              <div className="space-y-1.5" data-testid="live-blockers">
                <p className="text-sm font-medium">Before arming</p>
                <ul className="text-muted-foreground list-disc space-y-1 pl-5 text-xs">
                  {v.blockers.map((b) => (
                    <li key={b}>{b}</li>
                  ))}
                </ul>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2">
              {v.state.armed ? (
                <Button variant="outline" disabled={!t || busy} onClick={disarm} data-testid="live-disarm">
                  {busy ? <Loader2 className="animate-spin" /> : <ShieldOff />} Disarm
                </Button>
              ) : (
                <ArmDialog view={v} token={t} onDone={() => { rememberManualToken(token); reload() }} />
              )}
              <p className="text-muted-foreground text-xs">
                Terminal: <code className="font-mono">make live-status</code>, <code className="font-mono">make arm-live</code>,{' '}
                <code className="font-mono">make disarm-live</code>.
              </p>
            </div>
            {v.dry_run && v.active && (
              <div className="space-y-2">
                <p className="text-sm font-medium">Dry-run orders (not sent)</p>
                {v.dry_run_orders.length === 0 ? (
                  <p className="text-muted-foreground text-xs">None since the last restart. The audit log keeps every one.</p>
                ) : (
                  <Table data-testid="live-dry-run-orders">
                    <TableHeader>
                      <TableRow>
                        <TableHead>When</TableHead>
                        <TableHead>Symbol</TableHead>
                        <TableHead>Side</TableHead>
                        <TableHead>Type</TableHead>
                        <TableHead className="text-right">Qty</TableHead>
                        <TableHead className="text-right">Price</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {v.dry_run_orders.slice(0, 20).map((o) => (
                        <TableRow key={o.client_order_id + o.at}>
                          <TableCell className="text-muted-foreground">{ago(o.at)}</TableCell>
                          <TableCell className="font-mono">{o.symbol}</TableCell>
                          <TableCell>{o.side}</TableCell>
                          <TableCell>{o.type}</TableCell>
                          <TableCell className="text-right font-mono tabular-nums">{o.qty}</TableCell>
                          <TableCell className="text-right font-mono tabular-nums">{o.limit_price || o.stop_price || 'market'}</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  )
}
