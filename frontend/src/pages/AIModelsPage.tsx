import { Check, CircleAlert, Info, Minus, Settings2, TrendingDown, TrendingUp, Trophy, X } from 'lucide-react'
import { useMemo, useState } from 'react'

import { Empty, Kpi } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { usePolling } from '@/hooks/usePolling'
import { ago, etShort } from '@/lib/format'
import { cn } from '@/lib/utils'
import { getLeaderboard } from '@/services/api'
import type { Leaderboard, LeaderboardCell, LeaderboardModel, LeaderboardOutcome } from '@/types/api'

const LEADERBOARD_EVENTS = ['ai.shadow', 'signal', 'trade.closed', 'settings.changed'] as const
const RANGES = [7, 30, 90] as const

const pctText = (v: number | null | undefined, digits = 0) => (v === null || v === undefined ? '—' : `${v.toFixed(digits)}%`)
const signedPct = (v: number | null | undefined, digits = 1) =>
  v === null || v === undefined ? '—' : `${v > 0 ? '+' : v < 0 ? '−' : ''}${Math.abs(v).toFixed(digits)}%`
const secs = (ms: number) => (ms ? `${(ms / 1000).toFixed(1)}s` : '—')
const roleLabel: Record<LeaderboardModel['role'], string> = { primary: 'Primary', shadow: 'Shadow', 'primary+shadow': 'Primary · shadow' }

/** Accuracy with a thin bar (chart-2). */
function Meter({ value }: { value: number | null }) {
  if (value === null) return <span className="text-muted-foreground">—</span>
  return (
    <span className="inline-flex items-center justify-end gap-2">
      <span className="bg-muted hidden h-1.5 w-16 overflow-hidden rounded-full lg:block" aria-hidden>
        <span className="bg-chart-2 block h-full rounded-full" style={{ width: `${Math.max(2, Math.min(100, value))}%` }} />
      </span>
      <span className="w-12 text-right font-semibold tabular-nums">{pctText(value, 1)}</span>
    </span>
  )
}

function Head({ children, hint, className }: { children: React.ReactNode; hint: string; className?: string }) {
  return (
    <TableHead className={cn('text-right', className)}>
      <Tooltip>
        <TooltipTrigger className="cursor-help underline decoration-dotted underline-offset-4">{children}</TooltipTrigger>
        <TooltipContent className="max-w-64">{hint}</TooltipContent>
      </Tooltip>
    </TableHead>
  )
}

function LeaderTable({ b, selected, onSelect }: { b: Leaderboard; selected: string; onSelect: (m: string) => void }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-10">#</TableHead>
          <TableHead>Model</TableHead>
          <Head hint="Signals this model reviewed in the period.">Verdicts</Head>
          <Head hint="Approved winners plus vetoed losers, over signals whose outcome is known.">Accuracy</Head>
          <Head hint="Accuracy minus the strategy-alone win rate on the same signals. Positive means the model adds value as a filter.">Lift</Head>
          <Head hint="Share of the model's approvals (valid BUY at or above the gate threshold) that won.">Approval win rate</Head>
          <Head hint="Average return of the signals the model approved (realized trade or replay; replay ignores costs)." className="hidden lg:table-cell">Avg approved</Head>
          <Head hint="How often this shadow model's approve/veto matched the primary model's on the same signal.">Gate agreement</Head>
          <Head hint="Share of calls with missing or invalid output (fail safe: counted as a veto).">Invalid</Head>
          <Head hint="Average and 95th percentile response time.">Latency</Head>
        </TableRow>
      </TableHeader>
      <TableBody>
        {b.models.map((m) => (
          <TableRow key={m.model} onClick={() => onSelect(m.model)} data-state={selected === m.model ? 'selected' : undefined}
            className="cursor-pointer" aria-selected={selected === m.model}>
            <TableCell className="text-muted-foreground tabular-nums">
              {m.rank === 1 && m.accuracy_pct !== null ? <Trophy className="text-foreground size-4" aria-label="Top model" /> : m.rank}
            </TableCell>
            <TableCell>
              <div className="flex min-w-0 items-center gap-2">
                <span className={cn('truncate font-mono text-xs font-medium', !m.active && 'text-muted-foreground')}>{m.model}</span>
                <Badge variant={m.role === 'shadow' ? 'outline' : 'secondary'} className="h-5 px-1.5 text-[10px] font-medium">{roleLabel[m.role]}</Badge>
                {!m.active && <span className="text-muted-foreground text-[11px]">not configured</span>}
              </div>
            </TableCell>
            <TableCell className="text-right tabular-nums">
              {m.verdicts}
              {m.resolved > 0 && <span className="text-muted-foreground block text-[11px]">{m.resolved} resolved</span>}
            </TableCell>
            <TableCell className="text-right"><Meter value={m.accuracy_pct} /></TableCell>
            <TableCell className={cn('text-right tabular-nums', (m.lift_pct ?? 0) < 0 && 'font-semibold')}>{signedPct(m.lift_pct)}</TableCell>
            <TableCell className="text-right tabular-nums">
              {pctText(m.precision_pct)}
              {m.approved_wins + m.approved_losses > 0 && (
                <span className="text-muted-foreground block text-[11px]">{m.approved_wins} of {m.approved_wins + m.approved_losses}</span>
              )}
            </TableCell>
            <TableCell className="hidden text-right tabular-nums lg:table-cell">{signedPct(m.avg_approved_return_pct, 2)}</TableCell>
            <TableCell className="text-right tabular-nums">
              {m.role === 'primary' ? <span className="text-muted-foreground text-xs">is the gate</span> : pctText(m.agreement_pct)}
            </TableCell>
            <TableCell className={cn('text-right tabular-nums', m.invalid_rate > 0.1 && 'font-semibold')}>
              {m.verdicts ? pctText(m.invalid_rate * 100) : '—'}
            </TableCell>
            <TableCell className="text-right tabular-nums">
              {secs(m.avg_latency_ms)}
              {m.p95_latency_ms > 0 && <span className="text-muted-foreground block text-[11px]">p95 {secs(m.p95_latency_ms)}</span>}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function Quadrant({ label, value, sub, strong }: { label: string; value: number; sub: string; strong?: boolean }) {
  return (
    <div className={cn('rounded-lg border p-3', strong && 'bg-muted/60')}>
      <div className="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">{label}</div>
      <div className="text-2xl font-semibold tabular-nums">{value}</div>
      <div className="text-muted-foreground text-xs">{sub}</div>
    </div>
  )
}

/** Verdict mix colours from the chart palette (D-029). */
const mixColor: Record<string, string> = { BUY: 'bg-chart-up', SELL: 'bg-chart-down', HOLD: 'bg-chart-3', NO_ACTION: 'bg-chart-4' }

function ModelDetail({ m, minConfidence }: { m: LeaderboardModel; minConfidence: number }) {
  const mix = [
    ['BUY', m.buys],
    ['HOLD', m.holds],
    ['SELL', m.sells],
    ['NO_ACTION', m.no_actions],
    ['Invalid', m.invalid],
  ] as const
  const total = Math.max(1, m.verdicts)
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 font-mono text-base">{m.model}</CardTitle>
        <CardDescription>
          {roleLabel[m.role]} · {m.verdicts} verdicts · last {m.last_verdict_at ? ago(m.last_verdict_at) : 'never'}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div>
          <div className="text-muted-foreground mb-2 text-xs">
            Decisions vs outcomes ({m.resolved} resolved, approve = valid BUY ≥ {Math.round(minConfidence * 100)}%)
          </div>
          <div className="grid grid-cols-2 gap-2">
            <Quadrant label="Approved · won" value={m.approved_wins} sub="good calls" strong />
            <Quadrant label="Approved · lost" value={m.approved_losses} sub="let a loser through" />
            <Quadrant label="Vetoed · won" value={m.vetoed_wins} sub="missed winners" />
            <Quadrant label="Vetoed · lost" value={m.vetoed_losses} sub="losers avoided" strong />
          </div>
        </div>
        <div className="space-y-1.5">
          <div className="text-muted-foreground text-xs">Verdict mix</div>
          {mix.map(([k, v]) => (
            <div key={k} className="grid grid-cols-[5.5rem_1fr_2.5rem] items-center gap-3 text-xs">
              <span className="font-mono">{k}</span>
              <span className="bg-muted h-1.5 overflow-hidden rounded-full">
                <span className={cn('block h-full rounded-full', mixColor[k] ?? 'bg-muted-foreground/60')}
                  style={{ width: `${(v / total) * 100}%` }} />
              </span>
              <span className="text-right tabular-nums">{v}</span>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  )
}

function OutcomeBadge({ o }: { o: LeaderboardOutcome }) {
  if (!o.known) return <span className="text-muted-foreground text-xs">Pending</span>
  const Icon = o.win ? TrendingUp : TrendingDown
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className={cn('inline-flex items-center gap-1 text-xs tabular-nums', !o.win && 'font-semibold')}>
        <Icon className="size-3.5" aria-hidden />
        {signedPct(o.return_pct, 2)}
      </span>
      <span className="text-muted-foreground text-[11px]">{o.source === 'trade' ? 'trade' : `replay · ${o.exit}`}</span>
    </span>
  )
}

function VerdictCell({ c, o }: { c?: LeaderboardCell; o: LeaderboardOutcome }) {
  if (!c) return <Minus className="text-muted-foreground/50 ml-auto size-3.5" aria-label="no verdict" />
  if (!c.valid)
    return (
      <span className="text-muted-foreground text-xs" title={c.error}>
        invalid
      </span>
    )
  const right = o.known && c.approves === o.win
  return (
    <span className="inline-flex items-center justify-end gap-1.5 text-xs" title={`${c.action} ${c.confidence.toFixed(2)} · ${secs(c.latency_ms)}`}>
      <span className={cn('font-mono', c.approves ? 'font-semibold' : 'text-muted-foreground')}>
        {c.action === 'NO_ACTION' ? 'NO' : c.action} {c.confidence.toFixed(2)}
      </span>
      {o.known &&
        (right ? <Check className="size-3.5" aria-label="right call" /> : <X className="text-muted-foreground size-3.5" aria-label="wrong call" />)}
    </span>
  )
}

function RecentSignals({ b }: { b: Leaderboard }) {
  const models = b.models.filter((m) => m.verdicts > 0).map((m) => m.model)
  if (!b.recent.length) return <Empty>No reviewed entry signals in this period yet.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Signal</TableHead>
          <TableHead>Outcome</TableHead>
          {models.map((m) => (
            <TableHead key={m} className="max-w-36 truncate text-right font-mono text-xs">{m}</TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {b.recent.map((s) => (
          <TableRow key={s.uid}>
            <TableCell>
              <span className="font-mono text-xs font-medium">{s.symbol}</span>
              <span className="text-muted-foreground ml-2 text-xs">{etShort(s.at)}</span>
            </TableCell>
            <TableCell><OutcomeBadge o={s.outcome} /></TableCell>
            {models.map((m) => (
              <TableCell key={m} className="text-right"><VerdictCell c={s.verdicts[m]} o={s.outcome} /></TableCell>
            ))}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function Body({ b }: { b: Leaderboard }) {
  const [picked, setPicked] = useState('')
  const selected = b.models.find((m) => m.model === picked) ?? b.models[0]
  const leader = b.models.find((m) => m.rank === 1 && m.accuracy_pct !== null)
  return (
    <div className="space-y-6">
      {b.shadow_models.length === 0 && (
        <Alert>
          <Info />
          <AlertTitle>No shadow models configured</AlertTitle>
          <AlertDescription>
            <p>
              Add up to three installed Ollama models under Settings → Local AI → Shadow models. They review the same entry signals after each
              decision, in the background, and are scored here. They can never approve, block or size a trade.
            </p>
          </AlertDescription>
        </Alert>
      )}
      <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
        <Kpi label="Signals reviewed" value={b.signals} sub={`${b.resolved} with a known outcome`} />
        <Kpi label="Strategy alone" value={pctText(b.baseline.win_rate_pct, 1)}
          sub={b.baseline.resolved ? `win rate · avg ${signedPct(b.baseline.avg_return_pct, 2)}` : 'needs resolved signals'} />
        <Kpi label="Leader" value={<span className="block truncate font-mono text-lg">{leader?.model ?? '—'}</span>}
          sub={leader ? `${pctText(leader.accuracy_pct, 1)} accuracy · ${signedPct(leader.lift_pct)} lift` : 'needs resolved signals'} />
        <Kpi label="Gate threshold" value={`${Math.round(b.min_confidence * 100)}%`}
          sub={b.primary_model ? <span className="font-mono">{b.primary_model}</span> : 'AI off: no primary model'} />
      </div>
      <Card>
        <CardHeader>
          <CardTitle>Leaderboard</CardTitle>
          <CardDescription>Ranked by accuracy, then evidence, reliability and speed. Select a row for details.</CardDescription>
        </CardHeader>
        <CardContent className="overflow-x-auto">
          {b.models.length ? <LeaderTable b={b} selected={selected?.model ?? ''} onSelect={setPicked} /> : <Empty>No model verdicts yet.</Empty>}
        </CardContent>
      </Card>
      <div className="grid items-start gap-6 xl:grid-cols-3">
        {selected ? <ModelDetail m={selected} minConfidence={b.min_confidence} /> : <Card><CardContent><Empty>Nothing to show yet.</Empty></CardContent></Card>}
        <Card className="xl:col-span-2">
          <CardHeader>
            <CardTitle>Recent signals</CardTitle>
            <CardDescription>Each model's verdict on the same entry signal. Bold = would approve; ✓ / ✕ = right or wrong call once the outcome is known.</CardDescription>
          </CardHeader>
          <CardContent className="overflow-x-auto">
            <RecentSignals b={b} />
          </CardContent>
        </Card>
      </div>
      <p className="text-muted-foreground max-w-3xl text-xs leading-relaxed">
        Outcomes come from the simulated trade when the signal was taken, otherwise from a replay of the would-be trade over stored bars: entry at
        the signal price, exit at the stop (checked first), the target, or the session close; costs are ignored. Shadow verdicts are recorded
        separately from the decision path and never change a decision. Small samples are noisy: compare models over dozens of resolved signals.
      </p>
    </div>
  )
}

export function AIModelsPage() {
  const [days, setDays] = useState<number>(30)
  const load = useMemo(() => (s: AbortSignal) => getLeaderboard(days, s), [days])
  const res = usePolling(load, 60_000, LEADERBOARD_EVENTS)
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-muted-foreground text-sm">
          {res.kind === 'ready' ? (
            <>
              {res.data.shadow_models.length} shadow model{res.data.shadow_models.length === 1 ? '' : 's'} · updated {ago(res.data.generated_at)}
            </>
          ) : (
            'Loading…'
          )}
        </p>
        <div className="flex items-center gap-2">
          <ToggleGroup type="single" variant="outline" size="sm" value={String(days)} onValueChange={(v) => v && setDays(Number(v))} aria-label="Period">
            {RANGES.map((r) => (
              <ToggleGroupItem key={r} value={String(r)} className="data-[state=on]:bg-foreground data-[state=on]:text-background px-3 tabular-nums">
                {r}d
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <Button variant="outline" size="sm" asChild>
            <a href="#/settings">
              <Settings2 /> Shadow models
            </a>
          </Button>
        </div>
      </div>
      {res.kind === 'loading' && <Skeleton className="h-96 w-full" />}
      {res.kind === 'error' && (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertTitle>Leaderboard unavailable</AlertTitle>
          <AlertDescription>{res.message}</AlertDescription>
        </Alert>
      )}
      {res.kind === 'ready' && <Body b={res.data} />}
    </div>
  )
}
