// Strategy lab: the local model proposes declarative rule strategies, each is
// replayed on all stored history with an in-sample / out-of-sample split, and
// the ones that pass can be activated. Activation only adds the strategy to
// the scanner; the deterministic risk engine still decides every entry.
import {
  Bot,
  Brain,
  CircleAlert,
  CircleCheck,
  CircleX,
  Database,
  FileText,
  FlaskConical,
  Loader2,
  MessageSquareCode,
  Play,
  Power,
  PowerOff,
  ShieldCheck,
  Sparkles,
  Square,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { EquityCurve, type EquityPoint } from '@/components/EquityCurve'
import { friendlyError, InlineError } from '@/components/LoadState'
import { Empty, Kpi, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import {
  Trace,
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from '@/components/ui/trace'
import { usePolling } from '@/hooks/usePolling'
import { ago } from '@/lib/format'
import { canActivate, sourceLabel } from '@/lib/lab'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { cn } from '@/lib/utils'
import {
  activateRuleStrategy,
  cancelLabRun,
  getLab,
  getLabRun,
  getRuleStrategy,
  retireRuleStrategy,
  startLabRun,
} from '@/services/api'
import type { LabGates, LabMetrics, LabOverview, LabPlan, LabRun, RuleStatus, RuleStrategy } from '@/types/api'

const pct = (v: number | undefined, digits = 2) =>
  v === undefined ? '—' : `${v > 0 ? '+' : v < 0 ? '−' : ''}${Math.abs(v).toFixed(digits)}%`
const pf = (m: LabMetrics) => (m.trades === 0 ? '—' : m.losses === 0 ? '∞' : m.profit_factor.toFixed(2))
const seconds = (ms: number) => `${(ms / 1000).toFixed(1)}s`

const statusLabel: Record<RuleStatus, string> = { candidate: 'Candidate', active: 'Active', retired: 'Retired', rejected: 'Rejected' }

function StatusBadge({ s }: { s: RuleStatus }) {
  const variant = s === 'active' ? 'default' : s === 'candidate' ? 'secondary' : 'outline'
  return (
    <Badge variant={variant} className={cn(s === 'rejected' && 'text-muted-foreground')} data-testid={`status-${s}`}>
      {statusLabel[s]}
    </Badge>
  )
}

function Raw({ text }: { text: string }) {
  return (
    <pre className="bg-muted text-foreground max-h-72 overflow-auto rounded-md p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap">
      {text}
    </pre>
  )
}

function gateList(g: LabGates): string[] {
  const out = [`at least ${g.min_trades} trades in total and ${g.min_oos_trades} out of sample`]
  if (g.require_is_profit && g.require_oos_profit) out.push('profitable both in and out of sample')
  else if (g.require_oos_profit) out.push('profitable out of sample')
  out.push(`out-of-sample profit factor ≥ ${g.min_oos_profit_factor}`)
  if (g.max_oos_drawdown_pct > 0) out.push(`out-of-sample drawdown ≤ ${g.max_oos_drawdown_pct}%`)
  return out
}

function DataCard({ plan, planError, gates, oosPct }: { plan: LabPlan | null; planError: string; gates: LabGates; oosPct: number }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Database className="size-4" /> Test data
        </CardTitle>
        <CardDescription>Every candidate is replayed on all stored history, with the same risk limits and costs as the simulation.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {plan ? (
          <>
            <div className="grid grid-cols-2 gap-3">
              <div className="rounded-lg border p-3">
                <div className="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">In sample</div>
                <div className="font-medium tabular-nums">{plan.in_from} → {plan.in_to}</div>
                <div className="text-muted-foreground text-xs">{plan.in_sessions} sessions · the AI sees these results</div>
              </div>
              <div className="bg-muted/60 rounded-lg border p-3">
                <div className="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">Out of sample</div>
                <div className="font-medium tabular-nums">{plan.out_from} → {plan.out_to}</div>
                <div className="text-muted-foreground text-xs">{plan.out_sessions} sessions · the last {oosPct}%, the real test</div>
              </div>
            </div>
            <p className="text-muted-foreground text-xs">
              {plan.symbols.length} symbols: <span className="font-mono">{plan.symbols.join(' ')}</span>
            </p>
          </>
        ) : (
          <Alert>
            <CircleAlert />
            <AlertTitle>No history to test on yet</AlertTitle>
            <AlertDescription>
              {friendlyError(planError)}{' '}
              <a className="underline underline-offset-4" href="#/backtest">Open Backtesting</a>
            </AlertDescription>
          </Alert>
        )}
        <div>
          <div className="text-muted-foreground mb-1 text-xs">To stay a candidate a strategy needs</div>
          <ul className="text-muted-foreground list-disc space-y-0.5 pl-5 text-xs">
            {gateList(gates).map((g) => <li key={g}>{g}</li>)}
          </ul>
        </div>
      </CardContent>
    </Card>
  )
}

function RunProgress({ run, onCancel, cancelling }: { run: LabRun; onCancel: () => void; cancelling: boolean }) {
  const frac = run.steps_total > 0 ? run.steps_done / run.steps_total : 0
  return (
    <Card className="py-4" data-testid="lab-progress">
      <CardContent className="space-y-2 px-6">
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span className="flex items-center gap-2 font-medium">
            <Loader2 className="size-4 animate-spin" /> {run.step || 'Starting'}
          </span>
          <span className="flex items-center gap-3">
            <span className="text-muted-foreground tabular-nums">
              {run.steps_total > 0 ? `${run.steps_done} of ${run.steps_total} candidates evaluated` : run.use_ai ? `asking ${run.model}` : 'preparing'}
            </span>
            <Button size="sm" variant="outline" className="h-7" disabled={cancelling} onClick={onCancel}>
              {cancelling ? <Loader2 className="animate-spin" /> : <Square />} Cancel
            </Button>
          </span>
        </div>
        <div className="bg-muted h-1.5 overflow-hidden rounded-full">
          <div className="bg-foreground h-full rounded-full transition-[width] duration-500" style={{ width: `${Math.max(frac * 100, 2)}%` }} />
        </div>
      </CardContent>
    </Card>
  )
}

function StrategiesTable({ rs, selected, onSelect }: { rs: RuleStrategy[]; selected?: string; onSelect: (id: string) => void }) {
  if (rs.length === 0) return <Empty>No rule strategies yet. Run the lab to have the local AI design some.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Strategy</TableHead>
          <TableHead>Status</TableHead>
          <TableHead className="text-right">Score</TableHead>
          <TableHead className="text-right">In sample</TableHead>
          <TableHead className="text-right">Out of sample</TableHead>
          <TableHead className="hidden text-right lg:table-cell">OOS trades</TableHead>
          <TableHead className="hidden text-right lg:table-cell">OOS PF</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rs.map((r) => {
          const ev = r.evaluation
          return (
            <TableRow key={r.id} onClick={() => onSelect(r.id)} data-state={selected === r.id ? 'selected' : undefined}
              className="cursor-pointer" aria-selected={selected === r.id}>
              <TableCell>
                <div className="font-medium">{r.name}</div>
                <div className="text-muted-foreground text-[11px]">{sourceLabel(r)}</div>
              </TableCell>
              <TableCell><StatusBadge s={r.status} /></TableCell>
              <TableCell className="text-right font-semibold tabular-nums">{r.score === null ? '—' : r.score.toFixed(1)}</TableCell>
              <TableCell className="text-right tabular-nums">{ev ? pct(ev.in_sample.metrics.return_pct) : '—'}</TableCell>
              <TableCell className="text-right font-medium tabular-nums">{ev ? pct(ev.out_of_sample.metrics.return_pct) : '—'}</TableCell>
              <TableCell className="hidden text-right tabular-nums lg:table-cell">{ev ? ev.out_of_sample.metrics.trades : '—'}</TableCell>
              <TableCell className="hidden text-right tabular-nums lg:table-cell">{ev ? pf(ev.out_of_sample.metrics) : '—'}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

function MetricsTable({ is, oos }: { is: LabMetrics; oos: LabMetrics }) {
  const rows: [string, (m: LabMetrics) => React.ReactNode][] = [
    ['Return', (m) => pct(m.return_pct)],
    ['Net P&L', (m) => <Pnl cents={m.net_pnl_cents} />],
    ['Trades', (m) => `${m.trades} (${m.wins}W / ${m.losses}L)`],
    ['Win rate', (m) => (m.trades ? `${(m.win_rate * 100).toFixed(0)}%` : '—')],
    ['Profit factor', pf],
    ['Max drawdown', (m) => `${m.max_drawdown_pct.toFixed(2)}%`],
    ['Buy and hold', (m) => pct(m.buy_hold_return_pct)],
    ['Entries refused by risk', (m) => m.entries_rejected],
  ]
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead />
          <TableHead className="text-right">In sample</TableHead>
          <TableHead className="text-right">Out of sample</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(([label, f]) => (
          <TableRow key={label}>
            <TableCell className="text-muted-foreground">{label}</TableCell>
            <TableCell className="text-right tabular-nums">{f(is)}</TableCell>
            <TableCell className="text-right font-medium tabular-nums">{f(oos)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

const toPoints = (pts: { time: string; equity_cents: number }[] | null | undefined): EquityPoint[] =>
  (pts ?? []).map((p) => ({ time: p.time, cents: p.equity_cents }))

/** How the strategy came to be, as an AI Elements style trace. */
function OriginTrace({ r }: { r: RuleStrategy }) {
  const ev = r.evaluation
  const fromAI = r.source === 'lab:ai'
  return (
    <Trace>
      <TraceLine>
        <TraceIcon>{fromAI ? <Bot /> : <FlaskConical />}</TraceIcon>
        <TraceTitle>{fromAI ? `Proposed by ${r.model || 'the local model'}` : 'Built-in seed strategy'}</TraceTitle>
        <TraceDescription>{ago(r.created_at)}</TraceDescription>
      </TraceLine>
      {r.rationale && (
        <TraceCollapsible defaultOpen>
          <TraceCollapsibleTrigger>
            <TraceLine>
              <TraceIcon><Brain /></TraceIcon>
              <TraceTitle>Rationale</TraceTitle>
            </TraceLine>
          </TraceCollapsibleTrigger>
          <TraceCollapsibleContent>
            <p className="text-foreground/90 text-sm" data-testid="lab-rationale">{r.rationale}</p>
          </TraceCollapsibleContent>
        </TraceCollapsible>
      )}
      <TraceCollapsible>
        <TraceCollapsibleTrigger>
          <TraceLine>
            <TraceIcon><CircleCheck /></TraceIcon>
            <TraceTitle>Rule spec passed validation</TraceTitle>
            <TraceDescription>data only, no code</TraceDescription>
          </TraceLine>
        </TraceCollapsibleTrigger>
        <TraceCollapsibleContent>
          <Raw text={JSON.stringify(r.spec, null, 2)} />
        </TraceCollapsibleContent>
      </TraceCollapsible>
      {ev ? (
        <>
          <TraceLine>
            <TraceIcon><FileText /></TraceIcon>
            <TraceTitle className="whitespace-normal">
              Replayed {ev.symbols.length} symbols, {ev.in_sample.sessions} + {ev.out_of_sample.sessions} sessions
            </TraceTitle>
            <TraceDescription>{seconds(ev.duration_ms)}</TraceDescription>
          </TraceLine>
          <TraceLine status={ev.passed ? undefined : 'error'} className={ev.passed ? 'text-foreground' : undefined}>
            <TraceIcon>{ev.passed ? <ShieldCheck /> : <CircleX />}</TraceIcon>
            <TraceTitle className="whitespace-normal">
              {ev.passed ? 'Passed every evaluation gate' : `Failed: ${ev.reasons.join('; ')}`}
            </TraceTitle>
          </TraceLine>
        </>
      ) : (
        <TraceLine status="pending">
          <TraceIcon><FileText /></TraceIcon>
          <TraceTitle>Not evaluated yet</TraceTitle>
        </TraceLine>
      )}
    </Trace>
  )
}

function StrategyDetail({ id, token, onChanged }: { id: string; token: string; onChanged: () => void }) {
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; r: RuleStrategy }>({ kind: 'loading' })
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [nonce, setNonce] = useState(0)
  useEffect(() => {
    const ctrl = new AbortController()
    getRuleStrategy(id, ctrl.signal)
      .then((r) => setState({ kind: 'ready', r }))
      .catch((e: unknown) => !ctrl.signal.aborted && setState({ kind: 'error', message: e instanceof Error ? e.message : String(e) }))
    return () => ctrl.abort()
  }, [id, nonce])
  if (state.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (state.kind === 'error') return <InlineError what="the strategy" message={state.message} />
  const r = state.r
  const ev = r.evaluation
  const act = async (fn: typeof activateRuleStrategy) => {
    setBusy(true)
    setErr('')
    try {
      await fn(r.id, token)
      setNonce((n) => n + 1)
      onChanged()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const isPts = toPoints(ev?.in_sample.equity)
  const oosPts = toPoints(ev?.out_of_sample.equity)
  return (
    <Card data-testid="lab-detail">
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1">
            <CardTitle className="flex items-center gap-2">
              {r.name} <StatusBadge s={r.status} />
            </CardTitle>
            <CardDescription>
              <span className="font-mono text-[11px]">{r.id}</span>
              {r.status_reason ? ` · ${r.status_reason}` : ''}
            </CardDescription>
          </div>
          <div className="flex gap-2">
            {canActivate(r) && (
              <Button size="sm" disabled={busy || !token} onClick={() => void act(activateRuleStrategy)}>
                {busy ? <Loader2 className="animate-spin" /> : <Power />} Activate
              </Button>
            )}
            {(r.status === 'active' || r.status === 'candidate') && (
              <Button size="sm" variant="outline" disabled={busy || !token} onClick={() => void act(retireRuleStrategy)}>
                {busy ? <Loader2 className="animate-spin" /> : <PowerOff />} Retire
              </Button>
            )}
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-6">
        {err && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>Not changed</AlertTitle>
            <AlertDescription>{err}</AlertDescription>
          </Alert>
        )}
        {r.status === 'active' && (
          <p className="text-muted-foreground flex items-center gap-2 text-xs">
            <ShieldCheck className="size-4" /> Trading in the simulation{r.enabled ? '' : ' (disabled in Settings)'}. Every entry still goes through the risk engine.
          </p>
        )}
        <div>
          <div className="text-muted-foreground mb-2 text-xs font-medium tracking-wide uppercase">Rules</div>
          <ol className="list-decimal space-y-1 pl-5 text-sm" data-testid="lab-rules">
            {r.rules.map((line, i) => <li key={i}>{line}</li>)}
          </ol>
        </div>
        {ev && (
          <>
            <div>
              <div className="mb-2 flex flex-wrap items-baseline justify-between gap-2">
                <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">Equity</div>
                <div className="text-muted-foreground flex items-center gap-3 text-[11px]">
                  <span className="flex items-center gap-1"><span className="bg-chart-1 inline-block h-0.5 w-4" /> in sample</span>
                  <span className="flex items-center gap-1"><span className="border-chart-2 inline-block w-4 border-t-2 border-dashed" /> out of sample</span>
                </div>
              </div>
              {isPts.length + oosPts.length > 1 ? (
                <EquityCurve points={isPts.length > 1 ? isPts : oosPts} compare={isPts.length > 1 ? oosPts : undefined}
                  baselineCents={isPts[0]?.cents ?? oosPts[0]?.cents} height={200} />
              ) : (
                <Empty>No equity curve recorded.</Empty>
              )}
            </div>
            <MetricsTable is={ev.in_sample.metrics} oos={ev.out_of_sample.metrics} />
            <p className="text-muted-foreground text-xs">
              Score {ev.score.toFixed(2)}: {ev.score_rule}. Replays are saved on the{' '}
              <a className="underline underline-offset-4" href="#/backtest">Backtesting</a> page.
              {ev.warnings.length > 0 && ` Notes: ${ev.warnings.join(' ')}`}
            </p>
          </>
        )}
        <div>
          <div className="text-muted-foreground mb-2 text-xs font-medium tracking-wide uppercase">How it was made</div>
          <OriginTrace r={r} />
        </div>
      </CardContent>
    </Card>
  )
}

function RunTranscript({ id }: { id: string }) {
  const [run, setRun] = useState<LabRun | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    const ctrl = new AbortController()
    getLabRun(id, ctrl.signal).then(setRun).catch((e: unknown) => !ctrl.signal.aborted && setErr(String(e)))
    return () => ctrl.abort()
  }, [id])
  if (err) return <InlineError what="the lab run" message={err} />
  if (!run) return <Skeleton className="h-16 w-full" />
  if (!run.attempts?.length) return <p className="text-muted-foreground text-xs">The model was not asked in this run.</p>
  return (
    <Trace>
      {run.attempts.map((a) => (
        <div key={a.n} className="space-y-1">
          <TraceCollapsible>
            <TraceCollapsibleTrigger>
              <TraceLine>
                <TraceIcon><FileText /></TraceIcon>
                <TraceTitle>{a.n === 1 ? 'Prompt: history summary and rule language' : `Retry ${a.n - 1} with validation errors`}</TraceTitle>
                {a.prompt_tokens ? <TraceDescription>{a.prompt_tokens.toLocaleString()} tokens</TraceDescription> : null}
              </TraceLine>
            </TraceCollapsibleTrigger>
            <TraceCollapsibleContent>
              <Raw text={a.prompt} />
            </TraceCollapsibleContent>
          </TraceCollapsible>
          <TraceCollapsible>
            <TraceCollapsibleTrigger>
              <TraceLine>
                <TraceIcon><MessageSquareCode /></TraceIcon>
                <TraceTitle>{a.model} replied</TraceTitle>
                <TraceDescription>{seconds(a.latency_ms)}{a.completion_tokens ? ` · ${a.completion_tokens.toLocaleString()} tokens` : ''}</TraceDescription>
              </TraceLine>
            </TraceCollapsibleTrigger>
            <TraceCollapsibleContent>
              <Raw text={a.response || '(no reply)'} />
            </TraceCollapsibleContent>
          </TraceCollapsible>
          <TraceLine status={a.valid > 0 ? undefined : 'error'}>
            <TraceIcon>{a.valid > 0 ? <CircleCheck /> : <CircleX />}</TraceIcon>
            <TraceTitle className="whitespace-normal">
              {a.valid} valid spec{a.valid === 1 ? '' : 's'}
              {a.errors.length > 0 && ` · rejected: ${a.errors.slice(0, 3).join('; ')}${a.errors.length > 3 ? ' …' : ''}`}
            </TraceTitle>
          </TraceLine>
        </div>
      ))}
    </Trace>
  )
}

const runStatus: Record<LabRun['status'], string> = { running: 'Running', done: 'Done', failed: 'Failed', cancelled: 'Cancelled' }

function RunsCard({ runs }: { runs: LabRun[] }) {
  const [open, setOpen] = useState<string>()
  return (
    <Card>
      <CardHeader>
        <CardTitle>Lab runs</CardTitle>
        <CardDescription>What the model was asked, what it answered and what happened to each proposal.</CardDescription>
      </CardHeader>
      <CardContent>
        {runs.length === 0 ? (
          <Empty>No lab runs yet.</Empty>
        ) : (
          <ul className="divide-y">
            {runs.map((run) => {
              const passed = run.candidates.filter((c) => c.passed).length
              return (
                <li key={run.id} className="py-3">
                  <button type="button" className="flex w-full items-start justify-between gap-3 text-left" onClick={() => setOpen(open === run.id ? undefined : run.id)}>
                    <span className="min-w-0">
                      <span className="flex items-center gap-2 text-sm font-medium">
                        {run.use_ai ? <Sparkles className="size-3.5" /> : <FlaskConical className="size-3.5" />}
                        {run.use_ai ? run.model : 'Seeds only'}
                        <Badge variant={run.status === 'failed' ? 'destructive' : 'outline'} className="h-5 px-1.5 text-[10px]">{runStatus[run.status]}</Badge>
                      </span>
                      <span className="text-muted-foreground block text-xs">
                        {run.candidates.length} proposal{run.candidates.length === 1 ? '' : 's'} · {passed} passed · {run.trigger}
                        {run.error ? ` · ${run.error}` : ''}
                      </span>
                      {run.notes.length > 0 && <span className="text-muted-foreground block text-xs">{run.notes.join(' ')}</span>}
                    </span>
                    <span className="text-muted-foreground shrink-0 text-xs">{ago(run.started_at)}</span>
                  </button>
                  {open === run.id && (
                    <div className="mt-3 space-y-3">
                      {run.candidates.length > 0 && (
                        <ul className="space-y-1 text-xs">
                          {run.candidates.map((c, i) => (
                            <li key={`${c.strategy_id}-${i}`} className="flex justify-between gap-2">
                              <span>{c.name || c.strategy_id} <span className="text-muted-foreground">({c.outcome}{c.error ? `: ${c.error}` : ''})</span></span>
                              <span className="tabular-nums">{c.score !== undefined ? c.score.toFixed(1) : '—'}</span>
                            </li>
                          ))}
                        </ul>
                      )}
                      <RunTranscript id={run.id} />
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}

function Body({ d, reload }: { d: LabOverview; reload: () => void }) {
  const [tokenState, setToken] = useApiToken()
  const token = tokenOf(tokenState)
  const [useAI, setUseAI] = useState(true)
  const [busy, setBusy] = useState(false)
  const [cancelling, setCancelling] = useState(false)
  const [err, setErr] = useState('')
  const [selected, setSelected] = useState<string>()
  const running = d.current?.status === 'running'
  const sel = selected && d.strategies.some((r) => r.id === selected) ? selected : d.strategies[0]?.id
  const counts = useMemo(() => {
    const c: Record<RuleStatus, number> = { candidate: 0, active: 0, retired: 0, rejected: 0 }
    for (const r of d.strategies) c[r.status]++
    return c
  }, [d.strategies])
  const best = d.strategies.filter((r) => r.evaluation).sort((a, b) => (b.score ?? -1e9) - (a.score ?? -1e9))[0]

  const start = async () => {
    setBusy(true)
    setErr('')
    try {
      await startLabRun({ no_ai: !useAI || !d.ai_ready }, token)
      rememberManualToken(tokenState)
      reload()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const cancel = async () => {
    setCancelling(true)
    try {
      await cancelLabRun(token)
      reload()
    } catch {
      /* finished meanwhile */
    } finally {
      setCancelling(false)
    }
  }

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Kpi label="Active" value={counts.active} sub="trading in the simulation" />
        <Kpi label="Candidates" value={counts.candidate} sub="passed, not active" />
        <Kpi label="Rejected" value={counts.rejected} sub="failed a gate" />
        <Kpi label="Best out of sample" value={best ? pct(best.evaluation?.out_of_sample.metrics.return_pct) : '—'} sub={best?.name ?? 'nothing evaluated yet'} />
      </div>

      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-4">
          <div className="space-y-1">
            <div className="flex items-center gap-2 text-sm font-medium">
              <Sparkles className="size-4" /> Ask the local AI for new strategies
            </div>
            <p className="text-muted-foreground max-w-2xl text-xs">
              {d.ai_ready
                ? `${d.model} reads the history summary and past results, then writes rule strategies in a fixed, validated rule language. Each is tested on all stored data.`
                : 'Local AI is off or unavailable (turn it on in Settings). The lab still runs the built-in seed strategies.'}
            </p>
            <ApiTokenField state={tokenState} onChange={setToken} />
          </div>
          <div className="flex items-center gap-4">
            <div className="flex items-center gap-2">
              <Switch id="lab-ai" checked={useAI && d.ai_ready} disabled={!d.ai_ready} onCheckedChange={setUseAI} />
              <Label htmlFor="lab-ai" className="text-sm">Use local AI</Label>
            </div>
            <Button onClick={() => void start()} disabled={busy || running || !token || !d.plan} data-testid="lab-run">
              {busy ? <Loader2 className="animate-spin" /> : <Play />} Run lab
            </Button>
          </div>
        </CardContent>
      </Card>

      {err && (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertTitle>Lab run not started</AlertTitle>
          <AlertDescription>{err}</AlertDescription>
        </Alert>
      )}
      {running && d.current && <RunProgress run={d.current} onCancel={() => void cancel()} cancelling={cancelling || !token} />}
      {!running && d.current?.status === 'failed' && (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertTitle>The last lab run failed</AlertTitle>
          <AlertDescription>{d.current.error}</AlertDescription>
        </Alert>
      )}

      <div className="grid items-start gap-6 xl:grid-cols-5">
        <div className="space-y-6 xl:col-span-3">
          <Card>
            <CardHeader>
              <CardTitle>Rule strategies</CardTitle>
              <CardDescription>Ranked by score. Out-of-sample results count most: those sessions were never used to pick the strategy.</CardDescription>
            </CardHeader>
            <CardContent>
              <StrategiesTable rs={d.strategies} selected={sel} onSelect={setSelected} />
            </CardContent>
          </Card>
          {sel && <StrategyDetail key={sel} id={sel} token={token} onChanged={reload} />}
        </div>
        <div className="space-y-6 xl:col-span-2">
          <DataCard plan={d.plan} planError={d.plan_error} gates={d.gates} oosPct={d.oos_pct} />
          <RunsCard runs={d.runs} />
        </div>
      </div>
    </div>
  )
}

export function LabPage() {
  const [nonce, setNonce] = useState(0)
  const [fast, setFast] = useState(false) // poll quickly while a lab run is in progress
  const load = useCallback(
    (s: AbortSignal) =>
      getLab(s).then((d) => {
        setFast(d.current?.status === 'running')
        return d
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- nonce forces a reload
    [nonce],
  )
  const res = usePolling(load, fast ? 3_000 : 30_000, ['settings.changed'])
  return (
    <div className="space-y-6">
      <p className="text-muted-foreground max-w-3xl text-sm">
        The lab lets the local model design its own strategies from the stored history, then holds them to an out-of-sample test.
        Strategies are data in a validated rule language, never code. An active strategy only produces signals: the risk engine still decides every trade.
      </p>
      {res.kind === 'loading' && <Skeleton className="h-96 w-full" />}
      {res.kind === 'error' && <InlineError what="the strategy lab" message={res.message} />}
      {res.kind === 'ready' && <Body d={res.data} reload={() => setNonce((n) => n + 1)} />}
    </div>
  )
}
