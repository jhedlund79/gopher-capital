import { ArrowDownRight, ArrowUpRight, CircleAlert, Minus } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { StrategyBadge } from '@/components/StrategyBadge'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { PollView, friendlyError } from '@/components/LoadState'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { ago, exchangeTime, human } from '@/lib/format'
import { NewsFlagBadges } from '@/components/NewsPanel'
import { strategyName } from '@/lib/strategies'
import { getLastScan, getSignals } from '@/services/api'
import { getNews } from '@/services/marketContext'
import type { NewsFlags } from '@/types/marketContext'
import type { ScanResult, Signal, StrategyAction, SymbolScan } from '@/types/api'

const num = (v: number | undefined, digits = 2) => (v === undefined ? '—' : v.toFixed(digits))
const pct = (v: number | undefined) => (v === undefined ? '—' : `${(v * 100).toFixed(2)}%`)

export function ActionBadge({ action }: { action: StrategyAction }) {
  if (action === 'ENTER_LONG')
    return (
      <Badge variant="success">
        <ArrowUpRight /> Enter long
      </Badge>
    )
  if (action === 'EXIT_LONG')
    return (
      <Badge variant="outline">
        <ArrowDownRight /> Exit
      </Badge>
    )
  return (
    <span className="text-muted-foreground inline-flex items-center gap-1 text-xs">
      <Minus className="size-3" /> No setup
    </span>
  )
}

function failedChecks(s: SymbolScan): string {
  const failed = s.evaluation?.entry_checks.filter((c) => !c.passed).map((c) => c.name.replaceAll('_', ' ')) ?? []
  const ind = s.evaluation?.indicators ?? {}
  // Opening-range rows have no RSI/VWAP: show the range they break out of.
  const range = ind.range_high !== undefined && ind.range_low !== undefined ? `range ${ind.range_low.toFixed(2)}–${ind.range_high.toFixed(2)}` : ''
  return [range, failed.length ? `fails: ${failed.join(', ')}` : ''].filter(Boolean).join(' · ')
}

function ScanTable({ scan, picks, flags }: { scan: ScanResult; picks?: string[]; flags?: Record<string, NewsFlags> }) {
  const multi = (scan.strategies?.length ?? 1) > 1
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Symbol</TableHead>
          {multi && <TableHead>Strategy</TableHead>}
          <TableHead className="text-right">Price</TableHead>
          <TableHead className="text-right">RSI</TableHead>
          <TableHead className="text-right">Rel. vol</TableHead>
          <TableHead className="text-right">Momentum</TableHead>
          <TableHead className="text-right">vs VWAP</TableHead>
          <TableHead>Setup</TableHead>
          <TableHead>Why</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {scan.symbols.map((s) => {
          const ind = s.evaluation?.indicators ?? {}
          const vsVwap = ind.vwap ? ind.close / ind.vwap - 1 : undefined
          return (
            <TableRow key={`${s.symbol}|${s.strategy_id ?? ''}`}>
              <TableCell className="font-mono font-medium">
                <span className="inline-flex items-center gap-2">
                  {s.symbol}
                  {picks?.includes(s.symbol) && (
                    <Badge variant="outline" className="px-1.5 py-0 font-sans text-[10px] font-normal" title="Added by today's screener">screener</Badge>
                  )}
                  <NewsFlagBadges flags={flags?.[s.symbol]} />
                </span>
              </TableCell>
              {multi && (
                <TableCell>
                  <StrategyBadge id={s.strategy_id} />
                </TableCell>
              )}
              <TableCell className="text-right tabular-nums">{num(ind.close)}</TableCell>
              <TableCell className="text-right tabular-nums">{num(ind.rsi, 1)}</TableCell>
              <TableCell className="text-right tabular-nums" title={ind.volume_ratio !== undefined ? 'Bar volume vs today’s average' : undefined}>
                {num(ind.relative_volume ?? ind.volume_ratio)}
              </TableCell>
              <TableCell className="text-right tabular-nums">{pct(ind.momentum)}</TableCell>
              <TableCell className="text-right tabular-nums">{pct(vsVwap)}</TableCell>
              <TableCell>{s.evaluation ? <ActionBadge action={s.evaluation.action} /> : <span className="text-xs">Skipped</span>}</TableCell>
              <TableCell className="text-muted-foreground max-w-72 truncate text-xs" title={s.skipped || failedChecks(s) || s.evaluation?.note}>
                {s.skipped || s.evaluation?.note || failedChecks(s)}
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

function SignalList({ signals }: { signals: Signal[] }) {
  if (signals.length === 0) return <p className="text-muted-foreground text-sm">No signals recorded yet.</p>
  return (
    <ul className="divide-y text-sm">
      {signals.map((s) => (
        <li key={s.id} className="grid grid-cols-[3.5rem_1fr_auto] items-center gap-x-3 gap-y-1 py-2 sm:grid-cols-[3.5rem_minmax(0,1fr)_5rem_12rem_auto]">
          <span className="font-mono font-medium">{s.symbol}</span>
          <span className="flex min-w-0 items-center gap-2">
            <ActionBadge action={s.action} />
            <StrategyBadge id={s.strategy_id} />
          </span>
          <span className="hidden text-right tabular-nums sm:block">{s.price.toFixed(2)}</span>
          <span className="text-muted-foreground hidden text-xs sm:block">{exchangeTime(s.bar_start)}</span>
          <Badge variant="secondary" className="justify-self-end" title={s.status_reason}>{human(s.status)}</Badge>
        </li>
      ))}
    </ul>
  )
}

/** picks, when given, tags symbols that today's screener added. */
export function ScannerPanel({ pollMs = 15_000, picks }: { pollMs?: number; picks?: string[] }) {
  const scan = usePolling(getLastScan, pollMs)
  const signals = usePolling(getSignals, pollMs)
  const news = usePolling(getNews, 60_000)
  const flags = news.kind === 'ready' ? Object.fromEntries(news.data.symbols.map((n) => [n.symbol, n.flags])) : undefined

  return (
    <Card className="md:col-span-2">
      <CardHeader>
        <CardTitle>Scanner</CardTitle>
        <CardDescription>
          {scan.kind === 'ready' && scan.data.scan
            ? `${(scan.data.scan.strategies?.map((x) => x.id) ?? [scan.data.scan.strategy_id]).map(strategyName).join(' + ')} on stored bars`
            : 'Strategy on stored bars'}
          {scan.kind === 'ready' && scan.data.scan && ` · session ${scan.data.scan.session_date} · ran ${ago(scan.data.scan.ran_at)}`}
        </CardDescription>
        {scan.kind === 'ready' && scan.data.scan && (
          <CardAction>
            <Badge variant={scan.data.scan.live ? 'success' : 'outline'}>{scan.data.scan.live ? 'Live' : 'Informational'}</Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-6">
        {scan.kind === 'loading' && <Skeleton className="h-40 w-full" />}
        {scan.kind === 'error' && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>Scanner unavailable</AlertTitle>
            <AlertDescription>{friendlyError(scan.message)}</AlertDescription>
          </Alert>
        )}
        {scan.kind === 'ready' && !scan.data.scan && (
          <p className="text-muted-foreground text-sm">No scan yet. Scans run after each market-data sync while the market is open.</p>
        )}
        {scan.kind === 'ready' && scan.data.scan?.error && (
          <Alert>
            <CircleAlert />
            <AlertTitle>Last scan could not run</AlertTitle>
            <AlertDescription>{scan.data.scan.error}</AlertDescription>
          </Alert>
        )}
        {scan.kind === 'ready' && scan.data.scan && scan.data.scan.symbols.length > 0 && <ScanTable scan={scan.data.scan} picks={picks} flags={flags} />}
        <div className="space-y-2">
          <h3 className="text-sm font-medium">Recent signals</h3>
          <PollView state={signals} what="signals" skeleton="h-10">{(d) => <SignalList signals={d.signals} />}</PollView>
        </div>
      </CardContent>
    </Card>
  )
}
