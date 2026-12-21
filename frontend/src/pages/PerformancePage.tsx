import { Download } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useMemo, useState } from 'react'

import { BarList, DailyPnlChart, DrawdownChart } from '@/components/charts'
import { EquityCurve } from '@/components/EquityCurve'
import { ProfitCheckCard } from '@/components/ProfitCheckCard'
import { SessionPicker } from '@/components/SessionPicker'
import { StrategyResultsTable } from '@/components/StrategyResults'
import { Empty, Kpi, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { navigate } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { etShort, human, usd, sessionDay } from '@/lib/format'
import { rowsFromGroups, strategyLabel } from '@/lib/strategies'
import { exportUrl, getPerformance } from '@/services/api'
import type { PerfStats, Trade } from '@/types/api'

export const pct = (v: number, digits = 2) => `${v >= 0 ? '+' : '−'}${Math.abs(v).toFixed(digits)}%`
const ratio = (v: number) => (v === 0 ? '—' : v.toFixed(2))

function KpiGrid({ st }: { st: PerfStats }) {
  return (
    <div className="grid grid-cols-2 gap-4 md:grid-cols-4 xl:grid-cols-6">
      <Kpi label="Net P&L" value={<Pnl cents={st.net_pnl_cents} />} sub={pct(st.return_pct)} />
      <Kpi label="Win rate" value={st.trades ? `${Math.round(st.win_rate * 100)}%` : '—'} sub={`${st.wins} won · ${st.losses} lost`} />
      <Kpi label="Profit factor" value={ratio(st.profit_factor)} sub={`Payoff ${ratio(st.payoff_ratio)}`} />
      <Kpi label="Expectancy" value={<Pnl cents={st.expectancy_cents} />} sub="per trade" />
      <Kpi label="Max drawdown" value={usd(-st.max_drawdown_cents)} sub={`${st.max_drawdown_pct.toFixed(2)}% from peak`} />
      <Kpi label="Costs" value={usd(st.fees_cents + st.slippage_cents)} sub={`Fees ${usd(st.fees_cents)} · slip ${usd(st.slippage_cents)}`} />
    </div>
  )
}

function Facts({ st }: { st: PerfStats }) {
  const rows: [string, string][] = [
    ['Average win', usd(st.avg_win_cents)],
    ['Average loss', usd(st.avg_loss_cents)],
    ['Realized / unrealized', `${usd(st.realized_pnl_cents, true)} / ${usd(st.unrealized_pnl_cents, true)}`],
    ['Average hold', st.trades ? `${Math.round(st.avg_hold_minutes)} min` : '—'],
    ['Longest win / loss streak', `${st.max_win_streak} / ${st.max_loss_streak}`],
    ['Trading days (up / down)', `${st.trading_days} (${st.positive_days} / ${st.negative_days})`],
    ['Daily Sharpe (annualised)', st.trading_days >= 5 ? ratio(st.daily_sharpe) : 'needs 5+ days'],
    ['Current drawdown', usd(-st.current_drawdown_cents)],
  ]
  return (
    <dl className="divide-y text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="flex items-center justify-between gap-4 py-2 first:pt-0 last:pb-0">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="font-medium tabular-nums">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

function TradeLine({ label, t }: { label: string; t?: Trade }) {
  if (!t) return null
  return (
    <button type="button" onClick={() => navigate(`/journal?trade=${t.id}`)}
      className="hover:bg-muted/60 flex w-full items-center justify-between gap-3 rounded-md px-2 py-2 text-left text-sm">
      <span className="min-w-0 flex-1">
        <span className="text-muted-foreground block text-[11px] font-medium tracking-wide uppercase">{label}</span>
        <span className="font-mono font-medium">{t.symbol}</span>
        <span className="text-muted-foreground ml-2 text-xs">{etShort(t.closed_at)} · {human(t.exit_reason)}{t.strategy ? ` · ${strategyLabel(t.strategy)}` : ''}</span>
      </span>
      <Pnl cents={t.net_pnl_cents} />
    </button>
  )
}

export function PerformancePage() {
  const [session, setSession] = useState('')
  const load = useMemo(() => (s: AbortSignal) => getPerformance(session, s), [session])
  const perf = usePolling(load, 30_000)

  if (perf.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (perf.kind === 'error')
    return (
      <Alert>
        <AlertTitle>{perf.message.includes('404') ? 'No performance yet' : 'Could not load performance'}</AlertTitle>
        <AlertDescription>
          {perf.message.includes('404') ? 'Start a simulation from Risk & controls. Statistics appear as soon as it trades.' : friendlyError(perf.message)}
        </AlertDescription>
      </Alert>
    )
  const { stats: st, session: sess } = perf.data
  const days = [...st.days].reverse()
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-muted-foreground text-sm">
          <span className="text-foreground font-medium">{sess.name || 'Simulation'}</span> · {sess.status} · started {etShort(sess.started_at)} ·
          capital {usd(sess.starting_capital_cents)}
        </p>
        <div className="flex items-center gap-2">
          <SessionPicker value={session} onChange={setSession} />
          <Button variant="outline" size="sm" asChild>
            <a href={exportUrl('trades.csv', session || sess.id)}>
              <Download /> Trades CSV
            </a>
          </Button>
        </div>
      </div>
      <KpiGrid st={st} />
      <ProfitCheckCard />
      <div className="grid gap-6 xl:grid-cols-3">
        <Card className="xl:col-span-2">
          <CardHeader>
            <CardTitle>Equity</CardTitle>
            <CardDescription>Account value over time; dashed line is the starting capital.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {st.equity.length > 1 ? (
              <>
                <EquityCurve points={st.equity.map((p) => ({ time: p.time, cents: p.equity_cents }))} baselineCents={st.starting_capital_cents} />
                <div>
                  <div className="text-muted-foreground mb-1 text-xs font-medium tracking-wide uppercase">Drawdown</div>
                  <DrawdownChart points={st.drawdown} />
                </div>
              </>
            ) : (
              <Empty>The equity curve appears after the first portfolio snapshots.</Empty>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>Statistics</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <Facts st={st} />
            <div className="border-t pt-3">
              <TradeLine label="Best trade" t={st.best_trade} />
              <TradeLine label="Worst trade" t={st.worst_trade} />
            </div>
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader>
          <CardTitle>Daily returns</CardTitle>
          <CardDescription>P&amp;L per trading day; dashed line is the cumulative total.</CardDescription>
          <CardAction>
            <Button variant="ghost" size="sm" asChild>
              <a href={exportUrl('daily.csv', session || sess.id)}>
                <Download /> CSV
              </a>
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          {st.days.length ? <DailyPnlChart days={st.days} /> : <Empty>No trading days yet.</Empty>}
          {days.length > 0 && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Date</TableHead>
                  <TableHead className="text-right">Start</TableHead>
                  <TableHead className="text-right">End</TableHead>
                  <TableHead className="text-right">Return</TableHead>
                  <TableHead className="text-right">Trades</TableHead>
                  <TableHead className="text-right">Fees</TableHead>
                  <TableHead className="text-right">P&amp;L</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {days.map((d) => (
                  <TableRow key={d.date}>
                    <TableCell className="whitespace-nowrap tabular-nums" title={d.date}>{sessionDay(d.date)}</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(d.start_equity_cents)}</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(d.end_equity_cents)}</TableCell>
                    <TableCell className="text-right tabular-nums">{pct(d.return_pct)}</TableCell>
                    <TableCell className="text-right tabular-nums">
                      {d.trades}
                      {d.trades > 0 && <span className="text-muted-foreground"> ({d.wins}W)</span>}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{usd(d.fees_cents)}</TableCell>
                    <TableCell className="text-right">
                      <Pnl cents={d.pnl_cents} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      {st.by_strategy && (
        <Card>
          <CardHeader>
            <CardTitle>By strategy</CardTitle>
            <CardDescription>Closed trades grouped by the strategy whose signal opened them. Every entry passed the same risk engine.</CardDescription>
          </CardHeader>
          <CardContent>
            <StrategyResultsTable rows={rowsFromGroups(st.by_strategy)} />
          </CardContent>
        </Card>
      )}
      <div className="grid gap-6 lg:grid-cols-3">
        {(
          [
            ['By symbol', 'Net P&L per symbol', st.by_symbol],
            ['By exit reason', 'How trades ended', st.by_exit_reason.map((g) => ({ ...g, key: human(g.key) }))],
            ['By entry time', 'Hour the position was opened (ET)', st.by_entry_hour],
          ] as const
        ).map(([title, desc, rows]) => (
          <Card key={title}>
            <CardHeader>
              <CardTitle>{title}</CardTitle>
              <CardDescription>{desc}</CardDescription>
            </CardHeader>
            <CardContent>
              {rows.length ? (
                <BarList
                  rows={rows.map((g) => ({ key: g.key, value: g.net_pnl_cents, sub: `${g.trades} · ${Math.round(g.win_rate * 100)}% won` }))}
                  format={(v) => usd(v, true)}
                />
              ) : (
                <Empty>No closed trades yet.</Empty>
              )}
            </CardContent>
          </Card>
        ))}
      </div>
      <p className="text-muted-foreground text-xs">
        Simulated results with virtual money. A short profitable period is not evidence of long-term profitability.
      </p>
    </div>
  )
}
