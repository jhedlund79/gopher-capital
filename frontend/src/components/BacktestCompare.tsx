import { ArrowRight, BrainCircuit, ExternalLink, GitCompareArrows, Trophy } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'

import { CompareChart, PnlBars } from '@/components/CompareChart'
import { Empty, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { usePolling } from '@/hooks/usePolling'
import { etShort, usd } from '@/lib/format'
import { variantLabel } from '@/lib/profiles'
import { getComparison } from '@/services/api'
import type { BacktestMetrics, Comparison, ComparisonSegment, ComparisonSummary, HeldOut } from '@/types/api'

const pct = (v: number) => `${v >= 0 ? '+' : '−'}${Math.abs(v).toFixed(2)}%`
const winRate = (m: BacktestMetrics) => (m.trades ? `${Math.round(m.win_rate * 100)}%` : '—')
const pf = (m: BacktestMetrics) => (m.losses ? m.profit_factor.toFixed(2) : m.wins ? '∞' : '—')

export function ComparisonsTable({ items, selected, onSelect }: { items: ComparisonSummary[]; selected?: string; onSelect: (id: string) => void }) {
  if (items.length === 0) return <Empty>No comparisons yet. Choose “Compare” above to run presets side by side.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Comparison</TableHead>
          <TableHead>Range</TableHead>
          <TableHead>Variants</TableHead>
          <TableHead>Checks</TableHead>
          <TableHead className="text-right">Best</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((c) => (
          <TableRow key={c.id} data-state={c.id === selected ? 'selected' : undefined} className="cursor-pointer" onClick={() => onSelect(c.id)}>
            <TableCell>
              <div className="font-medium">{c.name}</div>
              <div className="text-muted-foreground text-xs">{etShort(c.created_at)} · <span className="font-mono">{c.symbols.join(' ')}</span></div>
            </TableCell>
            <TableCell className="text-xs tabular-nums">{c.from} → {c.to}</TableCell>
            <TableCell className="text-xs">{c.variants.map(variantLabel).join(', ') || '—'}</TableCell>
            <TableCell>
              <div className="flex flex-wrap gap-1">
                {c.oos_pct > 0 && <Badge variant="outline">Walk-forward {c.oos_pct}%{c.folds ? ` × ${c.folds}` : ''}</Badge>}
                {c.ai_compare && <Badge variant="outline">AI gate</Badge>}
              </div>
            </TableCell>
            <TableCell className="text-right text-sm font-medium">{c.best ? variantLabel(c.best) : '—'}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function RunLink({ seg, onOpenRun }: { seg?: ComparisonSegment; onOpenRun: (id: string) => void }) {
  if (!seg) return null
  return (
    <Button variant="ghost" size="icon" className="size-7" aria-label="Open run details" title="Open this replay's full details"
      onClick={(e) => (e.stopPropagation(), onOpenRun(seg.run_id))}>
      <ExternalLink className="size-3.5" />
    </Button>
  )
}

/** Side-by-side results without a split. */
function FullTable({ c, onOpenRun }: { c: Comparison; onOpenRun: (id: string) => void }) {
  const best = Math.max(...c.rows.map((r) => r.full?.metrics.net_pnl_cents ?? -Infinity))
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Variant</TableHead>
          <TableHead className="text-right">Return</TableHead>
          <TableHead className="text-right">Net P&L</TableHead>
          <TableHead className="text-right">Trades</TableHead>
          <TableHead className="text-right">Win rate</TableHead>
          <TableHead className="text-right">Profit factor</TableHead>
          <TableHead className="text-right">Max DD</TableHead>
          <TableHead className="text-right">Blocked</TableHead>
          <TableHead className="w-8" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {c.rows.map((r) => {
          const m = r.full?.metrics
          if (!m) return null
          return (
            <TableRow key={r.variant}>
              <TableCell className="font-medium">
                <span className="flex items-center gap-2">
                  {r.label}
                  {m.net_pnl_cents === best && c.rows.length > 1 && <Trophy className="size-3.5" aria-label="Best" />}
                </span>
              </TableCell>
              <TableCell className="text-right tabular-nums">{pct(m.return_pct)}</TableCell>
              <TableCell className="text-right"><Pnl cents={m.net_pnl_cents} /></TableCell>
              <TableCell className="text-right tabular-nums">{m.trades}</TableCell>
              <TableCell className="text-right tabular-nums">{winRate(m)}</TableCell>
              <TableCell className="text-right tabular-nums">{pf(m)}</TableCell>
              <TableCell className="text-right tabular-nums">{usd(m.max_drawdown_cents)} <span className="text-muted-foreground text-xs">({m.max_drawdown_pct.toFixed(1)}%)</span></TableCell>
              <TableCell className="text-right tabular-nums">{m.entries_rejected}</TableCell>
              <TableCell><RunLink seg={r.full} onOpenRun={onOpenRun} /></TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

/** In-sample vs out-of-sample results side by side. */
function SplitTable({ c, onOpenRun }: { c: Comparison; onOpenRun: (id: string) => void }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead rowSpan={2}>Variant</TableHead>
          <TableHead colSpan={3} className="border-l text-center">In-sample (fit)</TableHead>
          <TableHead colSpan={4} className="border-l text-center">Out-of-sample (unseen)</TableHead>
          <TableHead rowSpan={2} className="border-l text-right">Held up?</TableHead>
        </TableRow>
        <TableRow>
          <TableHead className="border-l text-right">Net P&L</TableHead>
          <TableHead className="text-right">Trades</TableHead>
          <TableHead className="text-right">Win rate</TableHead>
          <TableHead className="border-l text-right">Net P&L</TableHead>
          <TableHead className="text-right">Trades</TableHead>
          <TableHead className="text-right">Win rate</TableHead>
          <TableHead className="text-right">Max DD</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {c.rows.map((r) => {
          const i = r.in_sample?.metrics
          const o = r.out_of_sample?.metrics
          if (!i || !o) return null
          const selected = c.split?.selected === r.variant
          const held = o.trades === 0 ? 'No trades' : i.net_pnl_cents > 0 && o.net_pnl_cents > 0 ? 'Yes' : i.net_pnl_cents > 0 ? 'No' : o.net_pnl_cents > 0 ? 'Improved' : 'Lost both'
          return (
            <TableRow key={r.variant} data-state={selected ? 'selected' : undefined}>
              <TableCell className="font-medium">
                <span className="flex items-center gap-2">
                  {r.label}
                  {selected && <Badge className="gap-1"><Trophy className="size-3" /> Picked in-sample</Badge>}
                </span>
              </TableCell>
              <TableCell className="border-l text-right"><span className="inline-flex items-center gap-1"><Pnl cents={i.net_pnl_cents} /><RunLink seg={r.in_sample} onOpenRun={onOpenRun} /></span></TableCell>
              <TableCell className="text-right tabular-nums">{i.trades}</TableCell>
              <TableCell className="text-right tabular-nums">{winRate(i)}</TableCell>
              <TableCell className="border-l text-right"><span className="inline-flex items-center gap-1"><Pnl cents={o.net_pnl_cents} /><RunLink seg={r.out_of_sample} onOpenRun={onOpenRun} /></span></TableCell>
              <TableCell className="text-right tabular-nums">{o.trades}</TableCell>
              <TableCell className="text-right tabular-nums">{winRate(o)}</TableCell>
              <TableCell className="text-right tabular-nums">{usd(o.max_drawdown_cents)}</TableCell>
              <TableCell className="border-l text-right text-sm font-medium">{held}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

const inProfit = (h: HeldOut) => `${h.profitable_periods} of ${h.periods}`

/** Held-out results of every variant in every window, and in total. */
function RollingTable({ c, onOpenRun }: { c: Comparison; onOpenRun: (id: string) => void }) {
  const folds = c.folds ?? []
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Variant</TableHead>
          {folds.map((f, i) => (
            <TableHead key={f.out_from} className="text-right">
              <div>Period {i + 1}</div>
              <div className="text-muted-foreground text-xs font-normal tabular-nums">{f.out_from.slice(5)} → {f.out_to.slice(5)}</div>
            </TableHead>
          ))}
          <TableHead className="border-l text-right">Total</TableHead>
          <TableHead className="text-right">In profit</TableHead>
          <TableHead className="text-right">Trades</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {c.rows.map((r) => (
          <TableRow key={r.variant}>
            <TableCell className="font-medium">{r.label}</TableCell>
            {folds.map((f, i) => (
              <TableCell key={f.out_from} className="text-right">
                <span className="inline-flex items-center gap-1">
                  {f.selected === r.variant && <Trophy className="size-3.5" aria-label="Picked in-sample" />}
                  <Pnl cents={r.folds?.[i]?.out_of_sample.metrics.net_pnl_cents ?? 0} />
                  <RunLink seg={r.folds?.[i]?.out_of_sample} onOpenRun={onOpenRun} />
                </span>
              </TableCell>
            ))}
            <TableCell className="border-l text-right font-medium">{r.held_out && <Pnl cents={r.held_out.net_pnl_cents} />}</TableCell>
            <TableCell className="text-right tabular-nums">{r.held_out && inProfit(r.held_out)}</TableCell>
            <TableCell className="text-right tabular-nums">{r.held_out?.trades}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** What following the best variant so far would have earned on unseen data. */
function RollingSummary({ c }: { c: Comparison }) {
  const h = c.walk_forward
  const folds = c.folds ?? []
  if (!h || !folds.length) return null
  const stats: [string, React.ReactNode, string][] = [
    ['Following the pick', <Pnl key="p" cents={h.net_pnl_cents} />, 'All held-out periods added up'],
    ['Periods in profit', inProfit(h), `${h.trades} trades in total`],
    ['Without the best period', <Pnl key="w" cents={h.without_best_cents} />, 'Shows if one stretch made the result'],
  ]
  return (
    <Card className="py-5" data-testid="walk-forward-rolling">
      <CardContent className="space-y-4 px-6">
        <div className="grid gap-6 sm:grid-cols-3">
          {stats.map(([k, v, note]) => (
            <div key={k}>
              <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{k}</div>
              <div className="text-xl font-semibold tabular-nums">{v}</div>
              <div className="text-muted-foreground text-xs">{note}</div>
            </div>
          ))}
        </div>
        <p className="text-muted-foreground text-xs">
          Before each period, the variant with the best result over the {folds[0].in_sessions} sessions leading up to it is picked, then traded on the next{' '}
          {folds[0].out_sessions} sessions. Each period starts again from the starting capital.
        </p>
      </CardContent>
    </Card>
  )
}

function AISection({ c, onOpenRun }: { c: Comparison; onOpenRun: (id: string) => void }) {
  const ai = c.ai
  if (!ai) return null
  const rows: [string, (m: BacktestMetrics) => React.ReactNode][] = [
    ['Net P&L', (m) => <Pnl cents={m.net_pnl_cents} />],
    ['Return', (m) => pct(m.return_pct)],
    ['Trades', (m) => m.trades],
    ['Win rate', winRate],
    ['Profit factor', pf],
    ['Max drawdown', (m) => usd(m.max_drawdown_cents)],
  ]
  return (
    <Card data-testid="ai-compare">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><BrainCircuit className="size-4" /> AI gate vs strategy only</CardTitle>
        <CardDescription>
          Replays the current settings twice: once on strategy and risk rules alone, once letting the local AI&apos;s stored reviews veto entries. No model is
          called during a backtest.
        </CardDescription>
        <CardAction><Badge variant={ai.available ? 'outline' : 'secondary'}>{ai.available ? `${ai.stored_reviews} stored reviews` : 'Unavailable'}</Badge></CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {!ai.available || !ai.with_ai || !ai.without_ai ? (
          <Alert>
            <AlertTitle>No AI comparison for this period</AlertTitle>
            <AlertDescription>{ai.reason}</AlertDescription>
          </Alert>
        ) : (
          <>
            <p className="text-muted-foreground text-sm">{ai.reason}</p>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Metric</TableHead>
                  <TableHead className="text-right">
                    <span className="inline-flex items-center gap-1">Strategy only <RunLink seg={ai.without_ai} onOpenRun={onOpenRun} /></span>
                  </TableHead>
                  <TableHead className="text-right">
                    <span className="inline-flex items-center gap-1">With AI gate <RunLink seg={ai.with_ai} onOpenRun={onOpenRun} /></span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map(([k, f]) => (
                  <TableRow key={k}>
                    <TableCell className="text-muted-foreground">{k}</TableCell>
                    <TableCell className="text-right tabular-nums">{f(ai.without_ai!.metrics)}</TableCell>
                    <TableCell className="text-right font-medium tabular-nums">{f(ai.with_ai!.metrics)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <CompareChart baselineCents={ai.without_ai.metrics.starting_capital_cents} height={240}
              series={[{ key: 'no-ai', label: 'Strategy only', points: ai.without_ai.equity }, { key: 'ai', label: 'With AI gate', points: ai.with_ai.equity }]} />
          </>
        )}
      </CardContent>
    </Card>
  )
}

export function ComparisonDetail({ id, onOpenRun }: { id: string; onOpenRun: (runId: string) => void }) {
  const load = useCallback((signal: AbortSignal) => getComparison(id, signal), [id])
  const res = usePolling(load, 300_000)
  const [part, setPart] = useState<'in_sample' | 'out_of_sample'>('out_of_sample')
  const [fold, setFold] = useState<number | null>(null)
  const c = res.kind === 'ready' ? res.data : undefined
  const split = c?.split
  const folds = c?.folds?.length ? c.folds : undefined
  const shown = folds ? Math.min(fold ?? folds.length - 1, folds.length - 1) : 0
  const series = useMemo(() => {
    if (!c) return []
    return c.rows
      .map((r) => ({ key: r.variant, label: r.label, seg: folds ? r.folds?.[shown]?.out_of_sample : split ? r[part] : r.full }))
      .filter((x): x is { key: string; label: string; seg: ComparisonSegment } => Boolean(x.seg))
  }, [c, split, folds, shown, part])
  if (res.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (res.kind === 'error' || !c) return <p className="text-muted-foreground text-sm">{res.kind === 'error' ? res.message : ''}</p>
  const capital = series[0]?.seg.metrics.starting_capital_cents
  const sel = split?.selected ? c.rows.find((r) => r.variant === split.selected) : undefined
  return (
    <div className="space-y-6" data-testid="comparison-detail">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-semibold tracking-tight"><GitCompareArrows className="size-5" /> {c.name}</h2>
          <p className="text-muted-foreground text-sm">
            {c.request.from} → {c.request.to} · {c.rows.length} variant{c.rows.length === 1 ? '' : 's'} · <span className="font-mono">{c.request.symbols.join(' ')}</span> ·
            computed in {(c.duration_ms / 1000).toFixed(1)} s
          </p>
        </div>
        <div className="flex gap-2">
          {split && <Badge variant="outline">Walk-forward · {split.oos_pct}% held out</Badge>}
          {folds && <Badge variant="outline">Walk-forward · {folds.length} held-out periods</Badge>}
          {c.ai && <Badge variant="outline">AI gate check</Badge>}
        </div>
      </div>
      {c.warnings.length > 0 && (
        <Alert>
          <AlertTitle>Read with care</AlertTitle>
          <AlertDescription>
            <ul className="list-disc pl-4">{c.warnings.map((w) => <li key={w}>{w}</li>)}</ul>
          </AlertDescription>
        </Alert>
      )}
      {split && (
        <Card className="py-5" data-testid="walk-forward">
          <CardContent className="grid items-center gap-6 px-6 md:grid-cols-[1fr_auto_1fr_1.4fr]">
            <div>
              <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">In-sample</div>
              <div className="font-semibold tabular-nums">{split.in_from} → {split.in_to}</div>
              <div className="text-muted-foreground text-xs">{split.in_sessions} sessions: variants compared here</div>
            </div>
            <ArrowRight className="text-muted-foreground hidden size-5 md:block" aria-hidden />
            <div>
              <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">Out-of-sample</div>
              <div className="font-semibold tabular-nums">{split.out_from} → {split.out_to}</div>
              <div className="text-muted-foreground text-xs">{split.out_sessions} sessions never used to choose</div>
            </div>
            <div className="md:border-l md:pl-6">
              <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">Walk-forward pick</div>
              {sel?.in_sample && sel.out_of_sample ? (
                <>
                  <div className="font-semibold">{sel.label}</div>
                  <div className="text-muted-foreground text-sm">
                    <Pnl cents={sel.in_sample.metrics.net_pnl_cents} /> in-sample, then{' '}
                    <span className="text-foreground font-medium"><Pnl cents={sel.out_of_sample.metrics.net_pnl_cents} /></span> on unseen data
                  </div>
                </>
              ) : <div className="text-muted-foreground text-sm">—</div>}
              <div className="text-muted-foreground mt-1 text-[11px]">Rule: {split.rule}</div>
            </div>
          </CardContent>
        </Card>
      )}
      {folds && <RollingSummary c={c} />}
      {c.rows.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>{folds ? 'Held-out results by period' : split ? 'In-sample vs out-of-sample' : 'Side by side'}</CardTitle>
            <CardDescription>
              Same symbols, dates, capital and costs; only the risk limits and strategy parameters differ. Open any replay for its trades and diagnostics.
              {folds && ' The trophy marks the variant picked before each period.'}
            </CardDescription>
          </CardHeader>
          <CardContent>{folds ? <RollingTable c={c} onOpenRun={onOpenRun} /> : split ? <SplitTable c={c} onOpenRun={onOpenRun} /> : <FullTable c={c} onOpenRun={onOpenRun} />}</CardContent>
        </Card>
      )}
      {series.length > 0 && (
        <div className="grid gap-6 xl:grid-cols-3">
          <Card className="xl:col-span-2">
            <CardHeader>
              <CardTitle>Equity curves</CardTitle>
              <CardDescription>Each variant&apos;s account value over {folds ? `held-out period ${shown + 1}` : <>the {split ? (part === 'in_sample' ? 'in-sample' : 'out-of-sample') : 'whole'} period</>}.</CardDescription>
              {folds && (
                <CardAction>
                  <ToggleGroup type="single" variant="outline" size="sm" value={String(shown)} onValueChange={(v) => v && setFold(Number(v))} aria-label="Held-out period">
                    {folds.map((f, i) => (
                      <ToggleGroupItem key={f.out_from} value={String(i)} aria-label={`Period ${i + 1}`} className="data-[state=on]:bg-foreground data-[state=on]:text-background px-3">{i + 1}</ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                </CardAction>
              )}
              {split && (
                <CardAction>
                  <ToggleGroup type="single" variant="outline" size="sm" value={part} onValueChange={(v) => v && setPart(v as typeof part)}>
                    <ToggleGroupItem value="in_sample" className="data-[state=on]:bg-foreground data-[state=on]:text-background px-3">In-sample</ToggleGroupItem>
                    <ToggleGroupItem value="out_of_sample" className="data-[state=on]:bg-foreground data-[state=on]:text-background px-3">Out-of-sample</ToggleGroupItem>
                  </ToggleGroup>
                </CardAction>
              )}
            </CardHeader>
            <CardContent>
              <CompareChart series={series.map((s) => ({ key: s.key, label: s.label, points: s.seg.equity }))} baselineCents={capital} />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Net P&L by variant</CardTitle>
              <CardDescription>{folds ? 'All held-out periods added up.' : split ? 'Out-of-sample result, with the in-sample result underneath.' : 'After fees and slippage.'}</CardDescription>
            </CardHeader>
            <CardContent>
              <PnlBars items={c.rows.flatMap((r) => {
                if (r.held_out) return [{ key: r.variant, label: r.label, cents: r.held_out.net_pnl_cents, note: `${inProfit(r.held_out)} periods in profit` }]
                const seg = split ? r.out_of_sample : r.full
                if (!seg) return []
                return [{ key: r.variant, label: r.label, cents: seg.metrics.net_pnl_cents,
                  note: split && r.in_sample ? `in-sample ${usd(r.in_sample.metrics.net_pnl_cents, true)}` : `${seg.metrics.trades} trades` }]
              })} />
            </CardContent>
          </Card>
        </div>
      )}
      <AISection c={c} onOpenRun={onOpenRun} />
    </div>
  )
}
