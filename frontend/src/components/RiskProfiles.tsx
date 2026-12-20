import { ArrowRight, Check, Gauge, Loader2, Shield, ShieldHalf, Zap } from 'lucide-react'
import { useCallback, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useLivePublish } from '@/hooks/useLiveEvents'
import { usePolling } from '@/hooks/usePolling'
import { human, usd } from '@/lib/format'
import { profileName } from '@/lib/profiles'
import { toast } from '@/lib/toast'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { cn } from '@/lib/utils'
import { applyProfile, getProfiles } from '@/services/api'
import type { ProfileChange, RiskProfile } from '@/types/api'

export const profileIcons: Record<string, typeof Shield> = { conservative: Shield, balanced: ShieldHalf, aggressive: Zap }

export const riskLabels: Record<string, string> = {
  max_open_positions: 'Max open positions',
  max_exposure_cents: 'Max total exposure',
  max_position_value_cents: 'Max position value',
  risk_per_trade_max_cents: 'Max risk per trade',
  risk_per_trade_min_cents: 'Target risk per trade',
  daily_loss_limit_cents: 'Daily loss shutdown',
  max_trades_per_day: 'Max entries per day',
}

export function fmtValue(c: ProfileChange, v: number | boolean): string {
  if (typeof v === 'boolean') return v ? 'On' : 'Off'
  if (c.money) return usd(v)
  if (c.key === 'momentum_min') return `${(v * 100).toFixed(2)}%`
  return String(v)
}

/** A compact fact line for a profile tile. */
function Facts({ p }: { p: RiskProfile }) {
  const rows: [string, string][] = [
    ['Positions', String(p.risk.max_open_positions)],
    ['Invested at most', usd(p.risk.max_exposure_cents)],
    ['Risk per trade', usd(p.risk.risk_per_trade_max_cents)],
    ['Daily loss stop', usd(p.risk.daily_loss_limit_cents)],
  ]
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-xs">
      {rows.map(([k, v]) => (
        <div key={k}>
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="font-medium tabular-nums">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

export function PreviewTable({ changes }: { changes: ProfileChange[] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Setting</TableHead>
          <TableHead className="text-right">Now</TableHead>
          <TableHead className="w-8" />
          <TableHead className="text-right">After</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {changes.map((c) => (
          <TableRow key={`${c.section}.${c.key}`}>
            <TableCell>
              <span className="font-medium">{c.section === 'risk' ? (riskLabels[c.key] ?? human(c.key)) : human(c.key)}</span>
              <span className="text-muted-foreground ml-2 text-xs">{c.section === 'risk' ? 'Risk limit' : 'Strategy'}</span>
            </TableCell>
            <TableCell className="text-muted-foreground text-right tabular-nums">{fmtValue(c, c.from)}</TableCell>
            <TableCell className="text-muted-foreground"><ArrowRight className="size-3.5" aria-hidden /></TableCell>
            <TableCell className="text-right font-semibold tabular-nums">{fmtValue(c, c.to)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** Risk-appetite presets: pick one, see exactly what changes, then apply. */
export function RiskProfilesCard({ token, version, onApplied }: { token: TokenState; version: number; onApplied: () => void }) {
  const [n, setN] = useState(0)
  const load = useCallback((s: AbortSignal) => getProfiles(s), [n, version]) // eslint-disable-line react-hooks/exhaustive-deps -- n/version force a reload
  const res = usePolling(load, 60_000)
  const [choice, setPicked] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const publish = useLivePublish()
  const view = res.kind === 'ready' ? res.data : undefined
  const active = view?.match.profile
  // Until the user picks one, preview the active preset (Balanced when custom).
  const picked = choice ?? (active === 'custom' ? 'balanced' : active)

  if (res.kind === 'loading') return <Skeleton className="h-80" />
  if (res.kind === 'error' || !view) return <Alert variant="destructive"><AlertDescription>{res.kind === 'error' ? res.message : 'Profiles unavailable'}</AlertDescription></Alert>
  const sel = view.profiles.find((p) => p.id === picked)
  const apply = async () => {
    if (!sel) return
    setBusy(true)
    setErr('')
    setMsg('')
    try {
      await applyProfile(sel.id, tokenOf(token))
      rememberManualToken(token)
      setMsg(`${sel.name} applied. New entries use these limits and parameters.`)
      setN((x) => x + 1)
      onApplied()
      // Header switch, Overview card and other views refresh too.
      publish({ type: 'settings.changed', data: { sections: ['risk', 'strategy'], profile: sel.id, origin: 'settings-card' } })
      toast({ kind: 'success', title: `Risk tolerance: ${sel.name}`, body: 'New entries use these limits now.' })
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const custom = active === 'custom'
  return (
    <Card data-testid="risk-profiles">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Gauge className="size-4" /> Risk tolerance</CardTitle>
        <CardDescription>
          Presets that set the risk limits and the strategy&apos;s entry filters together. Every preset stays inside the hard limits: never more than the
          $1,000 starting capital invested and never more than $5 at risk per trade.
        </CardDescription>
        <CardAction>
          <Badge variant={custom ? 'secondary' : 'outline'} data-testid="profile-active">
            {custom ? 'Custom' : `Active: ${profileName(active ?? '', view)}`}
          </Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-5">
        {custom && (
          <p className="text-muted-foreground text-sm">
            Your values were edited by hand, so they match no preset
            {view.match.risk !== 'custom' && ` (risk limits match ${profileName(view.match.risk, view)}; strategy parameters are custom)`}
            {view.match.params !== 'custom' && view.match.risk === 'custom' && ` (strategy parameters match ${profileName(view.match.params, view)}; risk limits are custom)`}
            . Applying a preset replaces both.
          </p>
        )}
        <div className="grid gap-3 md:grid-cols-3" role="radiogroup" aria-label="Risk profile">
          {view.profiles.map((p) => {
            const Icon = profileIcons[p.id] ?? Shield
            const isActive = p.id === active
            const isPicked = p.id === picked
            return (
              <button key={p.id} type="button" role="radio" aria-checked={isPicked} disabled={!p.available}
                onClick={() => (setPicked(p.id), setMsg(''), setErr(''))}
                className={cn('flex flex-col gap-3 rounded-lg border p-4 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring',
                  isPicked ? 'border-foreground bg-muted/40 ring-foreground ring-1' : 'hover:bg-muted/30',
                  !p.available && 'cursor-not-allowed opacity-50')}>
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-2 font-semibold"><Icon className="size-4" aria-hidden /> {p.name}</span>
                  {isActive && <Badge className="gap-1"><Check className="size-3" /> Active</Badge>}
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">{p.summary}</p>
                <Facts p={p} />
                {!p.available && <p className="text-xs font-medium">{p.unavailable_reason}</p>}
              </button>
            )
          })}
        </div>
        {sel && (
          <div className="space-y-3 rounded-lg border p-4" data-testid="profile-preview">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <h3 className="text-sm font-semibold">{sel.name}: what changes</h3>
              <span className="text-muted-foreground text-xs">
                {sel.preview.length === 0 ? 'Nothing: this preset is already in effect.' : `${sel.preview.length} value${sel.preview.length === 1 ? '' : 's'} change`}
              </span>
            </div>
            <ul className="text-muted-foreground list-disc space-y-0.5 pl-4 text-xs">
              {sel.highlights.map((h) => <li key={h}>{h}</li>)}
            </ul>
            {sel.preview.length > 0 && <PreviewTable changes={sel.preview} />}
          </div>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
        <Button size="sm" onClick={apply} disabled={!sel || !sel.available || sel.preview.length === 0 || busy || !tokenOf(token)}>
          {busy ? <Loader2 className="animate-spin" /> : <Check />} {sel ? `Apply ${sel.name}` : 'Apply'}
        </Button>
        <span className="text-muted-foreground ml-auto text-xs">
          {err ? <span className="text-foreground font-medium">{err}</span> : msg || 'Applies immediately. Open positions keep the stops they were opened with.'}
        </span>
      </CardFooter>
    </Card>
  )
}
