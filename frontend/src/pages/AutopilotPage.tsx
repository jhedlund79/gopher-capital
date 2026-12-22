import { ArrowRight, Brain, Check, CircleCheck, CircleX, FileText, Lock, Pause, Play, ShieldCheck, Square, Undo2, WandSparkles, X } from 'lucide-react'
import { useCallback, useState } from 'react'

import { PageTabs } from '@/components/PageTabs'
import { ApiTokenField } from '@/components/ApiTokenField'
import { PollView, friendlyError } from '@/components/LoadState'
import { StrategyBadge } from '@/components/StrategyBadge'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { SidebarMenuBadge } from '@/components/ui/sidebar'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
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
import { chartColors } from '@/lib/chartTheme'
import { ago, exchangeTime, human, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken, type TokenState } from '@/lib/token'
import {
  cancelAutopilot,
  getAutopilot,
  getAutopilotCandidates,
  getAutopilotHistory,
  approveAutopilotChange,
  dismissAutopilotChange,
  reanchorAutopilot,
  revertAutopilotChange,
  runAutopilot,
  saveAutopilotSettings,
} from '@/services/api'
import type {
  AutopilotChange,
  AutopilotPair,
  AutopilotParamDiff,
  AutopilotRun,
  AutopilotScored,
  AutopilotSettings,
  AutopilotStatus,
  LiveEventType,
} from '@/types/api'

const AP_EVENTS: readonly LiveEventType[] = ['alert', 'settings.changed', 'session']

const val = (v: unknown) => (v === undefined || v === null ? '—' : typeof v === 'number' ? String(Math.round(v * 1000) / 1000) : String(v))

const actionLabel: Record<AutopilotChange['action'], string> = {
  promote: 'Promoted',
  rollback: 'Rolled back',
  revert: 'Reverted by hand',
  reject: 'No change',
}

const scoredLabel: Record<AutopilotScored['status'], string> = {
  rejected: 'Out of bounds',
  failed: 'Replay failed',
  screened_out: 'Screened out',
  failed_guardrails: 'Failed guardrails',
  eligible: 'Eligible',
  promoted: 'Promoted',
  not_applied: 'Passed, not applied',
}

/** Before → after parameter table. */
export function DiffTable({ diff }: { diff: AutopilotParamDiff[] }) {
  if (!diff.length) return <p className="text-muted-foreground text-xs">No parameter changes.</p>
  return (
    <div className="divide-y rounded-md border text-xs">
      {diff.map((d) => (
        <div key={d.key} className="grid grid-cols-[minmax(0,1fr)_auto_auto_auto] items-center gap-2 px-3 py-1.5">
          <span className="truncate font-mono">{d.key}</span>
          <span className="text-muted-foreground font-mono tabular-nums line-through decoration-1">{val(d.from)}</span>
          <ArrowRight className="text-muted-foreground size-3" aria-hidden />
          <span className="font-mono font-semibold tabular-nums">{val(d.to)}</span>
        </div>
      ))}
    </div>
  )
}

/** Current vs candidate net P&L, in-sample and out-of-sample (chart palette, D-029). */
export function MetricBars({ baseline, candidate }: { baseline: AutopilotPair; candidate: AutopilotPair }) {
  const c = chartColors()
  const rows = [
    { label: 'In-sample', b: baseline.in_sample, k: candidate.in_sample },
    { label: 'Out-of-sample', b: baseline.out_of_sample, k: candidate.out_of_sample },
  ]
  const peak = Math.max(1, ...rows.flatMap((r) => [Math.abs(r.b?.net_pnl_cents ?? 0), Math.abs(r.k?.net_pnl_cents ?? 0)]))
  const bar = (cents: number | undefined, color: string) => {
    const w = cents === undefined ? 0 : (Math.abs(cents) / peak) * 50
    return (
      <span className="bg-muted relative block h-2 rounded-full" aria-hidden>
        <span className="absolute inset-y-0 left-1/2 w-px bg-current opacity-30" />
        {cents !== undefined && (
          <span className="absolute inset-y-0 rounded-full" style={{ background: color, width: `${Math.max(w, 0.5)}%`, left: cents < 0 ? `${50 - w}%` : '50%' }} />
        )}
      </span>
    )
  }
  return (
    <div className="space-y-2 text-xs" data-testid="metric-bars">
      <div className="text-muted-foreground flex gap-4">
        <span className="inline-flex items-center gap-1.5"><span className="size-2 rounded-full" style={{ background: c.neutral }} /> Current settings</span>
        <span className="inline-flex items-center gap-1.5"><span className="size-2 rounded-full" style={{ background: c.c1 }} /> Candidate</span>
      </div>
      {rows.map((r) => (
        <div key={r.label} className="grid grid-cols-[6.5rem_minmax(0,1fr)_5.5rem] items-center gap-x-3 gap-y-1">
          <span className="text-muted-foreground row-span-2">{r.label}</span>
          {bar(r.b?.net_pnl_cents, c.neutral)}
          <span className="text-right tabular-nums">{r.b ? usd(r.b.net_pnl_cents, true) : '—'}</span>
          {bar(r.k?.net_pnl_cents, c.c1)}
          <span className="text-right font-semibold tabular-nums">{r.k ? usd(r.k.net_pnl_cents, true) : '—'}</span>
        </div>
      ))}
    </div>
  )
}

function MetricsTable({ baseline, candidate }: { baseline: AutopilotPair; candidate: AutopilotPair }) {
  const cols = [
    ['Current · in', baseline.in_sample],
    ['Candidate · in', candidate.in_sample],
    ['Current · out', baseline.out_of_sample],
    ['Candidate · out', candidate.out_of_sample],
  ] as const
  const row = (label: string, f: (s: NonNullable<AutopilotPair['in_sample']>) => string) => (
    <TableRow>
      <TableCell className="text-muted-foreground">{label}</TableCell>
      {cols.map(([k, s]) => (
        <TableCell key={k} className="text-right tabular-nums">{s ? f(s) : '—'}</TableCell>
      ))}
    </TableRow>
  )
  return (
    <Table className="text-xs">
      <TableHeader>
        <TableRow>
          <TableHead />
          {cols.map(([k]) => <TableHead key={k} className="text-right">{k}</TableHead>)}
        </TableRow>
      </TableHeader>
      <TableBody>
        {row('Net P&L', (s) => usd(s.net_pnl_cents, true))}
        {row('Trades', (s) => String(s.trades))}
        {row('Win rate', (s) => `${(s.win_rate * 100).toFixed(0)}%`)}
        {row('Max drawdown', (s) => usd(s.max_drawdown_cents))}
        {row('Sessions', (s) => String(s.sessions))}
      </TableBody>
    </Table>
  )
}

/** Explanation in the trace pattern: what was proposed, what the numbers said, who wrote the words. */
function ChangeTrace({ ch }: { ch: AutopilotChange }) {
  const passed = ch.action === 'promote'
  return (
    <Trace>
      <TraceLine>
        <TraceIcon><FileText /></TraceIcon>
        <TraceTitle>
          {ch.action === 'rollback' || ch.action === 'revert'
            ? `Undid change #${ch.related_id ?? '?'} (${ch.action === 'rollback' ? 'automatic' : 'by hand'}), first proposed by ${ch.candidate.source}`
            : `Proposed by ${ch.candidate.source}${ch.candidate.model ? ` (${ch.candidate.model})` : ''}`}
        </TraceTitle>
      </TraceLine>
      {ch.candidate.rationale ? (
        <TraceCollapsible>
          <TraceCollapsibleTrigger>
            <TraceLine><TraceIcon><Brain /></TraceIcon><TraceTitle>Proposer's rationale</TraceTitle><TraceDescription>untrusted text</TraceDescription></TraceLine>
          </TraceCollapsibleTrigger>
          <TraceCollapsibleContent><p className="text-xs">{ch.candidate.rationale}</p></TraceCollapsibleContent>
        </TraceCollapsible>
      ) : null}
      <TraceCollapsible defaultOpen={!passed}>
        <TraceCollapsibleTrigger>
          <TraceLine status={passed || ch.action === 'revert' ? undefined : 'error'}>
            <TraceIcon>{passed ? <CircleCheck /> : <CircleX />}</TraceIcon>
            <TraceTitle className="whitespace-normal">
              {ch.action === 'reject' ? 'Guardrails rejected the best candidate' : ch.action === 'promote' ? 'Backtest numbers passed every guardrail' : human(ch.action)}
            </TraceTitle>
            <TraceDescription>{(ch.reasons ?? []).length} note{(ch.reasons ?? []).length === 1 ? '' : 's'}</TraceDescription>
          </TraceLine>
        </TraceCollapsibleTrigger>
        <TraceCollapsibleContent>
          <ul className="list-disc space-y-0.5 pl-4 text-xs">
            {(ch.reasons ?? []).map((r, i) => <li key={i}>{r}</li>)}
          </ul>
        </TraceCollapsibleContent>
      </TraceCollapsible>
      <TraceLine>
        <TraceIcon><WandSparkles /></TraceIcon>
        <TraceTitle>Explanation</TraceTitle>
        <TraceDescription>{ch.explanation_model ? `written by ${ch.explanation_model} from the metrics` : 'template text'}</TraceDescription>
      </TraceLine>
      <p className="text-foreground/90 pl-7 text-sm leading-relaxed">{ch.explanation}</p>
    </Trace>
  )
}

const statusVariant = (s: AutopilotChange['status']) => (s === 'confirmed' ? 'success' : s === 'monitoring' ? 'info' : 'outline')

function ChangeCard({ ch, token, onDone }: { ch: AutopilotChange; token: TokenState; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const revertible = ch.action === 'promote' && (ch.status === 'monitoring' || ch.status === 'confirmed')
  const revert = async () => {
    if (!window.confirm(`Revert change #${ch.id} and restore the previous ${ch.strategy_id} settings?`)) return
    setBusy(true)
    setMsg('')
    try {
      await revertAutopilotChange(ch.id, tokenOf(token))
      rememberManualToken(token)
      onDone()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const ev = ch.evidence
  const live = ev.live
  return (
    <li className="space-y-4 rounded-lg border p-4" data-testid={`change-${ch.id}`}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-muted-foreground font-mono text-xs">#{ch.id}</span>
        <span className="text-sm font-semibold">{actionLabel[ch.action]}</span>
        <StrategyBadge id={ch.strategy_id} />
        <Badge variant={statusVariant(ch.status)} className="capitalize">{human(ch.status)}</Badge>
        {ch.related_id ? <span className="text-muted-foreground text-xs">undoes #{ch.related_id}</span> : null}
        <span className="text-muted-foreground ml-auto text-xs" title={exchangeTime(ch.created_at)}>{ago(ch.created_at)}</span>
        {revertible && (
          <Button size="sm" variant="outline" onClick={revert} disabled={busy || !tokenOf(token)}>
            <Undo2 /> Revert
          </Button>
        )}
      </div>
      {msg && <p className="text-sm font-medium" role="alert">{msg}</p>}
      <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <div className="space-y-3">
          <DiffTable diff={ch.diff ?? []} />
          <MetricBars baseline={ev.baseline} candidate={ev.candidate} />
          {live && (
            <p className="text-muted-foreground text-xs">
              Live since promotion: {live.sessions} session{live.sessions === 1 ? '' : 's'}, {live.trades} trades, <Pnl cents={live.net_pnl_cents} className="text-foreground" />, drawdown {usd(live.max_drawdown_cents)}.
            </p>
          )}
        </div>
        <ChangeTrace ch={ch} />
      </div>
      <details className="text-xs">
        <summary className="text-muted-foreground cursor-pointer">Full metrics{ev.split ? ` · in ${ev.split.in_from} → ${ev.split.in_to}, out ${ev.split.out_from} → ${ev.split.out_to}` : ''}</summary>
        <div className="mt-2 overflow-x-auto"><MetricsTable baseline={ev.baseline} candidate={ev.candidate} /></div>
      </details>
    </li>
  )
}

function Leaderboard({ run, running, step }: { run: AutopilotRun | null; running: boolean; step?: string }) {
  if (!run) return <Empty>No autopilot run yet. The first runs tonight after the close, or press Run now.</Empty>
  const list = [...(run.candidates ?? [])].sort((a, b) => (a.rank ?? 999) - (b.rank ?? 999))
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground text-xs">
        {human(run.trigger)} run {ago(run.started_at)}
        {running ? ` · ${step || 'working'}…` : ` · ${run.outcome}`}
        {run.split ? ` · ${run.split.symbols.length} symbols, ${run.split.in_sessions} in-sample + ${run.split.out_sessions} out-of-sample sessions` : ''}
      </p>
      {Object.keys(run.sources ?? {}).length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {Object.entries(run.sources).map(([k, v]) => (
            <Badge key={k} variant="outline" className="font-normal"><span className="font-mono">{k}</span>: {v}</Badge>
          ))}
        </div>
      )}
      {list.length === 0 ? (
        <Empty>{running ? 'Collecting candidates…' : 'No candidates in this run.'}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">#</TableHead>
                <TableHead>Source</TableHead>
                <TableHead>Change</TableHead>
                <TableHead className="text-right">In-sample P&amp;L</TableHead>
                <TableHead className="text-right">Out-of-sample P&amp;L</TableHead>
                <TableHead className="text-right">Trades</TableHead>
                <TableHead className="text-right">OOS drawdown</TableHead>
                <TableHead>Verdict</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow className="bg-muted/40">
                <TableCell />
                <TableCell className="text-muted-foreground" colSpan={2}>Current settings (baseline)</TableCell>
                <TableCell className="text-right tabular-nums">{usd(run.baseline.in_sample?.net_pnl_cents, true)}</TableCell>
                <TableCell className="text-right tabular-nums">{usd(run.baseline.out_of_sample?.net_pnl_cents, true)}</TableCell>
                <TableCell className="text-right tabular-nums">{run.baseline.in_sample ? `${run.baseline.in_sample.trades} / ${run.baseline.out_of_sample?.trades ?? '—'}` : '—'}</TableCell>
                <TableCell className="text-right tabular-nums">{usd(run.baseline.out_of_sample?.max_drawdown_cents)}</TableCell>
                <TableCell />
              </TableRow>
              {list.map((s) => (
                <TableRow key={s.candidate.id}>
                  <TableCell className="text-muted-foreground tabular-nums">{s.rank ?? '—'}</TableCell>
                  <TableCell><span className="font-mono text-xs">{s.candidate.source}</span></TableCell>
                  <TableCell className="max-w-72">
                    <div className="flex items-center gap-2">
                      <StrategyBadge id={s.candidate.strategy_id} />
                      <span className="truncate font-mono text-[11px]" title={(s.diff ?? []).map((d) => `${d.key}: ${val(d.from)} → ${val(d.to)}`).join('\n')}>
                        {(s.diff ?? []).map((d) => `${d.key} ${val(d.to)}`).join(', ') || (s.candidate.kind === 'rules' ? 'rule strategy' : '—')}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{usd(s.result.in_sample?.net_pnl_cents, true)}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(s.result.out_of_sample?.net_pnl_cents, true)}</TableCell>
                  <TableCell className="text-right tabular-nums">{s.result.in_sample ? `${s.result.in_sample.trades} / ${s.result.out_of_sample?.trades ?? '—'}` : '—'}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(s.result.out_of_sample?.max_drawdown_cents)}</TableCell>
                  <TableCell>
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <span>
                          <Badge variant={s.status === 'promoted' ? 'success' : 'outline'} className="cursor-help font-normal">{scoredLabel[s.status]}</Badge>
                        </span>
                      </TooltipTrigger>
                      <TooltipContent className="max-w-80">
                        {(s.reasons ?? []).length ? (s.reasons ?? []).join(' · ') : 'Passed every check so far.'}
                      </TooltipContent>
                    </Tooltip>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}

type NumKey = 'max_drift_pct' | 'holdout_budget' | 'consistency_blocks' | 'margin_pct' | 'margin_cents' | 'max_drawdown_worsen_pct' | 'max_step_pct' | 'min_trades' | 'cooldown_hours' | 'monitor_sessions' | 'oos_pct' | 'nightly_candidates' | 'weekly_candidates' | 'rollback_drawdown_mult'

const numFields: { k: NumKey; label: string; help: string; scale?: number }[] = [
  { k: 'margin_pct', label: 'Beat by (%)', help: 'Out-of-sample net P&L must beat the current settings by this share…' },
  { k: 'margin_cents', label: 'Beat by at least ($)', help: '…or this amount, whichever is larger', scale: 100 },
  { k: 'max_drawdown_worsen_pct', label: 'Drawdown worsen (%)', help: 'How much larger the out-of-sample drawdown may be' },
  { k: 'min_trades', label: 'Min trades', help: 'In each half of the history' },
  { k: 'max_step_pct', label: 'Max step (%)', help: 'Per parameter, per cycle, as % of its allowed range' },
  { k: 'cooldown_hours', label: 'Cooldown (h)', help: 'Between promotions, and after a rollback' },
  { k: 'monitor_sessions', label: 'Monitor sessions', help: 'Watched this long before being confirmed' },
  { k: 'rollback_drawdown_mult', label: 'Rollback at drawdown ×', help: 'Of the backtest out-of-sample drawdown' },
  { k: 'oos_pct', label: 'Held out (%)', help: 'Most recent sessions kept for out-of-sample' },
  { k: 'nightly_candidates', label: 'Nightly candidates', help: '1–24' },
  { k: 'weekly_candidates', label: 'Weekly candidates', help: '1–60, Saturdays' },
  { k: 'max_drift_pct', label: 'Max drift (%)', help: 'Total distance from the anchor, as % of the range' },
  { k: 'holdout_budget', label: 'Holdout budget', help: 'Replays per holdout before it must roll forward' },
  { k: 'consistency_blocks', label: 'Consistency blocks', help: 'Holdout blocks; may trail in at most one' },
]

function SettingsCard({ s, st, token, setToken, onSaved }: {
  s: AutopilotSettings
  st: AutopilotStatus
  token: TokenState
  setToken: (t: string) => void
  onSaved: () => void
}) {
  const [form, setForm] = useState<AutopilotSettings>(s)
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const dirty = JSON.stringify(form) !== JSON.stringify(s)
  const save = async (patch: Partial<AutopilotSettings>) => {
    setBusy(true)
    setMsg('')
    try {
      await saveAutopilotSettings(patch, tokenOf(token))
      rememberManualToken(token)
      setMsg('Saved.')
      onSaved()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const toggle = (k: 'nightly' | 'weekly' | 'use_ai' | 'require_approval', label: string, help: string) => (
    <label className="flex items-start gap-3 rounded-lg border p-3">
      <Switch checked={form[k]} onCheckedChange={(c) => setForm({ ...form, [k]: c })} aria-label={label} />
      <span className="space-y-0.5">
        <span className="block text-sm font-medium">{label}</span>
        <span className="text-muted-foreground block text-xs">{help}</span>
      </span>
    </label>
  )
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="size-4" /> Guardrails</CardTitle>
        <CardDescription>
          A candidate is applied automatically only when the backtest numbers pass every guardrail. The local AI may propose candidates and
          explain a change; it never decides.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-4">
          {toggle('nightly', 'Nightly run', 'After the close on trading days')}
          {toggle('weekly', 'Weekly deeper run', 'Saturdays, more candidates')}
          {toggle('use_ai', 'Local AI', 'tuner:ai suggestions and plain-English explanations')}
          {toggle('require_approval', 'Ask before applying', 'Winners wait for your approval (always on with real money)')}
        </div>
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          {numFields.map((f) => (
            <div key={f.k} className="space-y-1">
              <Label htmlFor={`ap-${f.k}`} className="text-xs">{f.label}</Label>
              <Input id={`ap-${f.k}`} type="number" inputMode="decimal" className="h-8 tabular-nums"
                value={f.scale ? form[f.k] / f.scale : form[f.k]}
                onChange={(e) => {
                  const n = Number(e.target.value)
                  if (Number.isFinite(n)) setForm({ ...form, [f.k]: f.scale ? Math.round(n * f.scale) : n })
                }} />
              <p className="text-muted-foreground text-[11px] leading-snug">{f.help}</p>
            </div>
          ))}
        </div>
        <ApiTokenField state={token} onChange={setToken} />
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" disabled={!dirty || busy || !tokenOf(token)} onClick={() => save(form)}>Save guardrails</Button>
          {dirty && <Button size="sm" variant="ghost" onClick={() => setForm(s)}>Discard</Button>}
          {msg && <span className="text-sm" role="status">{msg}</span>}
        </div>
        <div className="rounded-lg border border-dashed p-3">
          <div className="mb-2 flex items-center gap-2 text-sm font-medium"><Lock className="size-4" /> Never tuned</div>
          <div className="flex flex-wrap gap-1.5">
            {st.never_tuned.map((n) => <Badge key={n} variant="secondary" className="font-normal">{n}</Badge>)}
          </div>
          <p className="text-muted-foreground mt-2 text-xs">
            The autopilot changes strategy parameters only, inside fixed bounds per parameter. Risk limits stay exactly as set on Risk &amp; controls.
          </p>
        </div>
      </CardContent>
    </Card>
  )
}

/** A winner waiting for approval (approval mode, D-047). */
function ProposalCard({ ch, token, onDone }: { ch: AutopilotChange; token: TokenState; onDone: () => void }) {
  const [busy, setBusy] = useState('')
  const [msg, setMsg] = useState('')
  const t = tokenOf(token)
  const act = async (kind: 'approve' | 'dismiss') => {
    setBusy(kind)
    setMsg('')
    try {
      await (kind === 'approve' ? approveAutopilotChange(ch.id, t) : dismissAutopilotChange(ch.id, t))
      rememberManualToken(token)
      onDone()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }
  const expires = new Date(new Date(ch.created_at).getTime() + 72 * 3600_000).toISOString()
  return (
    <Card className="border-info/50 bg-info/5" data-testid="autopilot-proposal">
      <CardHeader>
        <CardTitle>Proposed change #{ch.id} · {ch.strategy_id}</CardTitle>
        <CardDescription>
          Passed every guardrail and is waiting for you. Nothing changes until you approve; it is re-checked against the current settings first.
          Expires {exchangeTime(expires)}.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <DiffTable diff={ch.diff} />
        {ch.explanation && <p className="text-muted-foreground text-sm">{ch.explanation}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" disabled={!t || !!busy} onClick={() => act('approve')}><Check /> Approve and apply</Button>
          <Button size="sm" variant="outline" disabled={!t || !!busy} onClick={() => act('dismiss')}><X /> Dismiss</Button>
          {msg && <span className="text-sm font-medium" role="alert">{msg}</span>}
        </div>
      </CardContent>
    </Card>
  )
}

/** Drift anchors and the holdout budget: limits on how far and how often tuning may chase the data. */
function OverfitGuards({ st, token, onDone }: { st: AutopilotStatus; token: TokenState; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const s = st.settings
  const h = st.holdout
  const anchored = Object.keys(st.anchors ?? {})
  const t = tokenOf(token)
  const reanchor = async () => {
    setBusy(true)
    setMsg('')
    try {
      await reanchorAutopilot(t)
      rememberManualToken(token)
      setMsg('Anchors reset to the current parameters.')
      onDone()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card data-testid="overfit-guards">
      <CardHeader>
        <CardTitle>Limits on overfitting</CardTitle>
        <CardDescription>How far and how often tuning may chase the same data.</CardDescription>
      </CardHeader>
      <CardContent>
        <dl className="divide-y text-sm">
          <Fact k="Holdout budget" v={`${h?.peeks ?? 0} / ${s.holdout_budget}`}
            hint={h ? `${h.out_sessions} held-out sessions from ${h.out_from}` : 'No replay on the current holdout yet'} />
          <Fact k="Drift anchors" v={`±${s.max_drift_pct}%`}
            hint={anchored.length ? `${anchored.length} strateg${anchored.length === 1 ? 'y' : 'ies'} anchored` : 'Set on first run'} />
        </dl>
        <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
          <Button size="sm" variant="outline" disabled={!t || busy} onClick={reanchor}>Re-anchor here</Button>
          {msg && <span role="status">{msg}</span>}
        </div>
      </CardContent>
    </Card>
  )
}

const Fact = ({ k, v, hint }: { k: string; v: string; hint: string }) => (
  <div className="flex items-start justify-between gap-4 py-2.5 first:pt-0">
    <dt>{k}<span className="text-muted-foreground block text-xs">{hint}</span></dt>
    <dd className="font-medium tabular-nums">{v}</dd>
  </div>
)

function Body({ st, reload, token, setToken }: { st: AutopilotStatus; reload: () => void; token: TokenState; setToken: (t: string) => void }) {
  const [busy, setBusy] = useState('')
  const [msg, setMsg] = useState('')
  const hist = usePolling(useCallback((sig: AbortSignal) => getAutopilotHistory(sig), [st]), 30_000, AP_EVENTS) // eslint-disable-line react-hooks/exhaustive-deps -- st forces a reload
  const cands = usePolling(useCallback((sig: AbortSignal) => getAutopilotCandidates(sig), [st]), st.running ? 2_000 : 30_000, AP_EVENTS) // eslint-disable-line react-hooks/exhaustive-deps -- st forces a reload
  const s = st.settings
  const t = tokenOf(token)
  const act = async (kind: 'run' | 'cancel' | 'pause' | 'resume' | 'enable' | 'disable') => {
    setBusy(kind)
    setMsg('')
    try {
      if (kind === 'run') await runAutopilot(t)
      else if (kind === 'cancel') await cancelAutopilot(t)
      else await saveAutopilotSettings(kind === 'pause' || kind === 'resume' ? { paused: kind === 'pause' } : { enabled: kind === 'enable' }, t)
      rememberManualToken(token)
      reload()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }
  const last = st.last_run
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-2">
        <label className="flex items-center gap-2 rounded-lg border px-3 py-1.5">
          <Switch checked={s.enabled} disabled={!t || !!busy} onCheckedChange={(c) => act(c ? 'enable' : 'disable')} aria-label="Autopilot enabled" />
          <span className="text-sm font-medium">Autopilot {s.enabled ? 'on' : 'off'}</span>
        </label>
        {s.enabled && (
          <Button size="sm" variant="outline" disabled={!t || !!busy} onClick={() => act(s.paused ? 'resume' : 'pause')}>
            {s.paused ? <><Play /> Resume</> : <><Pause /> Pause</>}
          </Button>
        )}
        {st.running ? (
          <Button size="sm" variant="outline" disabled={!t || !!busy} onClick={() => act('cancel')}><Square /> Cancel run</Button>
        ) : (
          <Button size="sm" disabled={!t || !!busy} onClick={() => act('run')}><WandSparkles /> Run now</Button>
        )}
        {msg && <span className="text-sm font-medium" role="alert">{msg}</span>}
      </div>
      {s.paused && (
        <Alert>
          <Pause />
          <AlertTitle>Autopilot paused</AlertTitle>
          <AlertDescription>{s.paused_reason || 'No scheduled runs and no automatic changes until resumed.'}</AlertDescription>
        </Alert>
      )}
      <KpiGroup className="lg:grid-cols-4">
        <Kpi label="Next run" value={st.next_run ? <span className="text-lg">{exchangeTime(st.next_run)}</span> : '—'} sub={st.next_run_kind ? `${human(st.next_run_kind)} run` : 'Nothing scheduled'} />
        <Kpi label="Last run" value={<span className="text-lg">{st.running ? 'Running now' : last ? ago(last.started_at) : 'never'}</span>} sub={st.running ? st.step || 'working…' : last ? <span className="line-clamp-2">{last.outcome}</span> : 'Run now to start'} />
        <Kpi label="Changes" value={st.counts.promote ?? 0}
          sub={`${st.counts.rollback ?? 0} rolled back · ${st.counts.revert ?? 0} reverted · ${st.counts.reject ?? 0} rejected`} />
        <Kpi label="Approval" value={<span className="text-lg">{st.approval_required ? 'Required' : 'Automatic'}</span>}
          sub={st.approval_required ? 'Winners wait for you (72 h)' : 'Winners apply when every guardrail passes'} />
      </KpiGroup>
      {st.proposed && <ProposalCard ch={st.proposed} token={token} onDone={reload} />}
      {st.monitoring && (
        <Alert>
          <ShieldCheck />
          <AlertTitle>Watching change #{st.monitoring.id} ({st.monitoring.strategy_id})</AlertTitle>
          <AlertDescription>
            {st.monitoring.evidence.live
              ? `${st.monitoring.evidence.live.sessions} of ${s.monitor_sessions} sessions: ${usd(st.monitoring.evidence.live.net_pnl_cents, true)} over ${st.monitoring.evidence.live.trades} trades. `
              : `Confirmed after ${s.monitor_sessions} simulated sessions. `}
            Rolled back automatically on a drawdown breach or underperformance.
          </AlertDescription>
        </Alert>
      )}
      <PageTabs
        tabs={[
          {
            value: 'activity', label: 'Activity', content: (
              <>
                <Card>
                  <CardHeader>
                    <CardTitle>Candidate leaderboard</CardTitle>
                    <CardDescription>
                      Ranked on the in-sample history; the top {3} eligible are replayed on the held-out recent sessions. The first that passes every guardrail is applied.
                    </CardDescription>
                    {st.running && <CardAction><Badge variant="info">Running</Badge></CardAction>}
                  </CardHeader>
                  <CardContent>
                    <PollView state={cands} what="autopilot candidates" skeleton="h-40">{(d) => <Leaderboard run={d.run} running={d.running} step={d.step} />}</PollView>
                  </CardContent>
                </Card>
                <Card>
                  <CardHeader>
                    <CardTitle>Change timeline</CardTitle>
                    <CardDescription>Every promotion, rollback, revert and rejection, with the before/after settings and the numbers behind it.</CardDescription>
                  </CardHeader>
                  <CardContent>
                    <PollView state={hist} what="autopilot history" skeleton="h-40">
                      {(d) =>
                        d.changes.length ? (
                          <ol className="space-y-3">{d.changes.map((ch) => <ChangeCard key={ch.id} ch={ch} token={token} onDone={reload} />)}</ol>
                        ) : (
                          <Empty>No decisions yet.</Empty>
                        )
                      }
                    </PollView>
                  </CardContent>
                </Card>
              </>
            ),
          },
          {
            value: 'guardrails', label: 'Guardrails', keep: true, content: (
              <>
                <OverfitGuards st={st} token={token} onDone={reload} />
                <SettingsCard key={JSON.stringify(s)} s={s} st={st} token={token} setToken={setToken} onSaved={reload} />
              </>
            ),
          },
        ]}
      />
    </div>
  )
}

export function AutopilotPage() {
  const [n, setN] = useState(0)
  const [token, setToken] = useApiToken()
  const load = useCallback((sig: AbortSignal) => getAutopilot(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const st = usePolling(load, 5_000, AP_EVENTS)
  const reload = () => setN((x) => x + 1)
  if (st.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (st.kind === 'error')
    return (
      <Alert variant="destructive">
        <CircleX />
        <AlertTitle>Autopilot unavailable</AlertTitle>
        <AlertDescription>{friendlyError(st.message)}</AlertDescription>
      </Alert>
    )
  return <Body st={st.data} reload={reload} token={token} setToken={(v) => setToken(v)} />
}

/** Recent automatic change, for the header chip and the overview banner. */
function useRecentAutopilotChange(): AutopilotChange | undefined {
  const st = usePolling(getAutopilot, 60_000, AP_EVENTS)
  return st.kind === 'ready' ? st.data.recent : undefined
}

/** Sidebar badge on the Autopilot item after a recent automatic change. */
export function AutopilotChip() {
  const ch = useRecentAutopilotChange()
  if (!ch) return null
  return (
    <SidebarMenuBadge title={`Autopilot ${ch.action === 'rollback' ? 'rolled back' : 'changed'} ${ch.strategy_id} ${ago(ch.created_at)}`}
      className="bg-sidebar-accent text-[10px] font-normal" data-testid="autopilot-chip">
      {ch.action === 'rollback' ? 'rolled back' : 'new'}
    </SidebarMenuBadge>
  )
}

export function AutopilotBanner() {
  const ch = useRecentAutopilotChange()
  if (!ch) return null
  return (
    <div role="status" className="border-info/30 bg-info/5 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border px-4 py-2.5 text-sm">
      <WandSparkles className="text-info size-4 shrink-0" aria-hidden />
      <span className="font-medium">
        Autopilot {ch.action === 'rollback' ? 'rolled back' : 'changed'} {ch.strategy_id} {ago(ch.created_at)}
      </span>
      <span className="text-muted-foreground min-w-0 flex-1 basis-60 truncate" title={ch.explanation}>{ch.explanation}</span>
      <a href="#/autopilot" className="font-medium underline underline-offset-4">Review or revert</a>
    </div>
  )
}
