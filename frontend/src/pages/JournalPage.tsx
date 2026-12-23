import { ArrowRight, Bot, Check, Clock, ShieldCheck, Target, X } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useMemo } from 'react'

import { TradeChart } from '@/components/charts'
import { SymbolNewsCard } from '@/components/NewsPanel'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { StrategyBadge } from '@/components/StrategyBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { navigate, useHashParams } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { etShort, human, usd } from '@/lib/format'
import { strategyLabel, strategyName } from '@/lib/strategies'
import { cn } from '@/lib/utils'
import { getAllTrades, getJournal } from '@/services/api'
import type { Journal, Trade } from '@/types/api'

function TradeList({ trades, selected }: { trades: Trade[]; selected?: number }) {
  return (
    <ul className="divide-y" aria-label="Closed trades">
      {trades.map((t) => (
        <li key={t.id}>
          <button type="button" onClick={() => navigate(`/journal?trade=${t.id}`)}
            aria-current={t.id === selected ? 'true' : undefined}
            className={cn('hover:bg-muted/60 flex w-full items-center gap-3 px-3 py-2.5 text-left', t.id === selected && 'bg-muted')}>
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-2">
                <span className="font-mono text-sm font-semibold">{t.symbol}</span>
                <span className="text-muted-foreground text-xs">{t.qty} sh</span>
                {t.strategy && <span className="text-muted-foreground ml-auto text-[11px] tracking-wide uppercase">{strategyLabel(t.strategy)}</span>}
              </div>
              <div className="text-muted-foreground truncate text-xs">{etShort(t.closed_at)} · {human(t.exit_reason)}</div>
            </div>
            <Pnl cents={t.net_pnl_cents} className="text-sm" />
          </button>
        </li>
      ))}
    </ul>
  )
}

function CheckList({ checks }: { checks: { name: string; passed: boolean; blocking?: boolean; detail: string }[] }) {
  return (
    <ul className="space-y-1.5">
      {checks.map((c) => (
        <li key={c.name} className="flex items-start gap-2 text-sm">
          {c.passed ? <Check className="mt-0.5 size-4 shrink-0" /> : <X className="mt-0.5 size-4 shrink-0" />}
          <span className={cn('font-medium', !c.passed && 'underline decoration-dotted underline-offset-4')}>{human(c.name)}</span>
          <span className="text-muted-foreground min-w-0 flex-1 text-xs leading-5">{c.detail}</span>
          {c.blocking === false && <Badge variant="outline" className="text-[10px]">info</Badge>}
        </li>
      ))}
    </ul>
  )
}

function Detail({ j }: { j: Journal }) {
  const t = j.trade
  const accepted = j.risk_events.find((e) => e.kind === 'entry_accepted')
  const checks = accepted?.details?.checks ?? []
  const rec = j.analysis?.recommendation
  const stop = j.entry_order?.stop_cents ? j.entry_order.stop_cents / 100 : j.signal?.stop
  const target = j.entry_order?.target_cents ? j.entry_order.target_cents / 100 : j.signal?.target
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h2 className="font-mono text-2xl font-semibold tracking-tight">{t.symbol}</h2>
          <p className="text-muted-foreground text-sm">
            {t.qty} shares · {etShort(t.opened_at)} <ArrowRight className="inline size-3" /> {etShort(t.closed_at)}
          </p>
        </div>
        <div className="flex items-center gap-2">
          {(t.strategy || j.signal?.strategy_id) && <StrategyBadge id={t.strategy || j.signal?.strategy_id} />}
          <Badge variant="outline" className="capitalize">{human(t.exit_reason)}</Badge>
        </div>
      </div>
      <KpiGroup className="lg:grid-cols-4">
        <Kpi label="Net P&L" value={<Pnl cents={t.net_pnl_cents} />} sub={`Gross ${usd(t.gross_pnl_cents, true)} · fees ${usd(t.fees_cents)}`} />
        <Kpi label="Return" value={`${j.return_pct >= 0 ? '+' : '−'}${Math.abs(j.return_pct).toFixed(2)}%`} sub={`${t.entry_price.toFixed(2)} → ${t.exit_price.toFixed(2)}`} />
        <Kpi label="R multiple" value={j.r_multiple ? `${j.r_multiple >= 0 ? '+' : '−'}${Math.abs(j.r_multiple).toFixed(2)}R` : '—'} sub="P&L ÷ planned risk" />
        <Kpi label="Held" value={`${Math.round(j.hold_minutes)} min`} sub={stop ? `Stop ${stop.toFixed(2)} · target ${target?.toFixed(2) ?? '—'}` : undefined} />
      </KpiGroup>
      <Card>
        <CardHeader>
          <CardTitle>Price action</CardTitle>
          <CardDescription>5-minute bars around the trade with fills, stop and target.</CardDescription>
        </CardHeader>
        <CardContent>
          {j.bars.length ? <TradeChart bars={j.bars} fills={j.fills} stop={stop} target={target} entry={t.entry_price} /> : <Empty>No stored bars for this period.</Empty>}
        </CardContent>
      </Card>
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Target className="size-4" /> Why it entered</CardTitle>
            <CardDescription>
              {j.signal ? `${strategyName(j.signal.strategy_id)} signal at ${j.signal.price.toFixed(2)}, score ${j.signal.score.toFixed(2)}` : 'No linked signal'}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {j.signal?.reasons?.length ? <CheckList checks={j.signal.reasons} /> : <Empty>No strategy checks recorded.</Empty>}
            {j.signal?.indicators && (
              <dl className="grid grid-cols-3 gap-x-4 gap-y-2 border-t pt-3 text-xs">
                {Object.entries(j.signal.indicators).map(([k, v]) => (
                  <div key={k}>
                    <dt className="text-muted-foreground uppercase">{k.replace(/_/g, ' ')}</dt>
                    <dd className="font-mono tabular-nums">{Math.abs(v) < 10 ? v.toFixed(3) : v.toFixed(2)}</dd>
                  </div>
                ))}
              </dl>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Bot className="size-4" /> What the local AI said</CardTitle>
            <CardDescription>{j.analysis ? `${j.analysis.model} · ${j.analysis.latency_ms} ms` : 'No AI review for this entry'}</CardDescription>
          </CardHeader>
          <CardContent>
            {j.analysis && !j.analysis.valid && <p className="text-sm">Invalid response: {j.analysis.error}</p>}
            {rec && (
              <div className="space-y-3">
                <div className="flex items-center gap-3">
                  <Badge variant={rec.action === 'BUY' ? 'success' : 'outline'}>{rec.action}</Badge>
                  <span className="text-sm tabular-nums">{Math.round(rec.confidence * 100)}% confidence</span>
                </div>
                <p className="text-sm leading-relaxed">{rec.reasoning}</p>
                {rec.risk_flags?.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {rec.risk_flags.map((f) => (
                      <Badge key={f} variant="outline" className="text-xs">{f}</Badge>
                    ))}
                  </div>
                )}
              </div>
            )}
            {!j.analysis && <Empty>AI was off or advisory-only for this signal.</Empty>}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><ShieldCheck className="size-4" /> Risk checks</CardTitle>
            <CardDescription>{accepted ? accepted.message : 'Recorded for entries made after this feature shipped'}</CardDescription>
          </CardHeader>
          <CardContent>{checks.length ? <CheckList checks={checks} /> : <Empty>No risk decision stored.</Empty>}</CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Clock className="size-4" /> Fills</CardTitle>
            <CardDescription>Simulated executions with slippage and fees.</CardDescription>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Time</TableHead>
                  <TableHead>Side</TableHead>
                  <TableHead className="text-right">Qty</TableHead>
                  <TableHead className="text-right">Price</TableHead>
                  <TableHead className="text-right">Slippage</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {j.fills.map((f) => (
                  <TableRow key={f.id}>
                    <TableCell className="text-muted-foreground text-xs">{etShort(f.filled_at)}</TableCell>
                    <TableCell className="uppercase">{f.side}</TableCell>
                    <TableCell className="text-right tabular-nums">{f.qty}</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(f.price_cents)}</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(f.slippage_cents)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            {j.notes.length > 0 && (
              <ul className="text-muted-foreground mt-3 list-disc space-y-1 pl-5 text-xs">
                {j.notes.map((n) => <li key={n}>{n}</li>)}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
      <SymbolNewsCard symbol={t.symbol} />
    </div>
  )
}

export function JournalPage() {
  const params = useHashParams()
  const trades = usePolling(getAllTrades, 30_000)
  const list = trades.kind === 'ready' ? trades.data.trades : []
  const selected = Number(params.get('trade')) || list[0]?.id
  const load = useMemo(() => (s: AbortSignal) => (selected ? getJournal(selected, s) : Promise.reject(new Error('none'))), [selected])
  const journal = usePolling(load, 60_000)

  if (trades.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (trades.kind === 'error') return <Alert><AlertTitle>Could not load trades</AlertTitle><AlertDescription>{friendlyError(trades.message)}</AlertDescription></Alert>
  if (list.length === 0)
    return (
      <Card>
        <CardContent>
          <Empty>No closed trades yet. Every trade the simulation closes appears here with its full story.</Empty>
        </CardContent>
      </Card>
    )
  return (
    <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-[18rem_minmax(0,1fr)]">
      <Card className="py-0 lg:sticky lg:top-20">
        <CardContent className="max-h-[calc(100vh-8rem)] overflow-y-auto px-0">
          <TradeList trades={list} selected={selected} />
        </CardContent>
      </Card>
      <div>
        {journal.kind === 'loading' && <Skeleton className="h-96 w-full" />}
        {journal.kind === 'error' && <Alert><AlertTitle>Could not load this trade</AlertTitle><AlertDescription>{friendlyError(journal.message)}</AlertDescription></Alert>}
        {journal.kind === 'ready' && <Detail j={journal.data} />}
      </div>
    </div>
  )
}
