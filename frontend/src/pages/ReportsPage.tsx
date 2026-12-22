import { ChevronsDownUp, ChevronsUpDown, Download, FileText, Loader2, Printer, RefreshCw } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useEffect, useMemo, useState } from 'react'
import { flushSync } from 'react-dom'

import { DailyPnlChart } from '@/components/charts'
import { EquityCurve } from '@/components/EquityCurve'
import { MonthlyReports } from '@/components/MonthlyReports'
import { SessionPicker } from '@/components/SessionPicker'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { StrategyResultsTable } from '@/components/StrategyResults'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { navigate, useHashParams } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { etShort, exchangeTime, human, sessionDay, usd } from '@/lib/format'
import { strategyLabel } from '@/lib/strategies'
import { tokenOf, useApiToken } from '@/lib/token'
import { exportUrl, generateFinalReport, getDailyReports, getFinalReport } from '@/services/api'
import type { DailySummary, FinalReport } from '@/types/api'

const pct = (v: number) => `${v >= 0 ? '+' : '−'}${Math.abs(v).toFixed(2)}%`

function DayCard({ d }: { d: DailySummary }) {
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        <div className="flex items-baseline justify-between gap-3">
          <CardTitle className="text-sm" title={d.date}>{sessionDay(d.date)}</CardTitle>
          <Pnl cents={d.day.pnl_cents} className="text-lg font-semibold" />
        </div>
        <CardDescription>{d.headline}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 px-4">
        <div className="text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs">
          <span>Equity {usd(d.day.start_equity_cents)} → {usd(d.day.end_equity_cents)}</span>
          <span>Fees {usd(d.day.fees_cents)}</span>
          <span>Cumulative {usd(d.cumulative_pnl_cents, true)}</span>
          <span>{d.signals} entry signals</span>
          <span>{d.ai_vetoes} AI vetoes</span>
          <span>{d.risk_rejections} risk rejections</span>
          {d.halted && <Badge variant="danger" className="text-[10px]">Halted</Badge>}
        </div>
        {d.trades.length > 0 && (
          <ul className="divide-y rounded-md border">
            {d.trades.map((t) => (
              <li key={t.id}>
                <button type="button" onClick={() => navigate(`/journal?trade=${t.id}`)}
                  className="hover:bg-muted/50 flex w-full items-center gap-3 px-3 py-2 text-left text-sm">
                  <span className="w-14 font-mono font-medium">{t.symbol}</span>
                  <span className="text-muted-foreground flex-1 text-xs">{t.qty} sh · {t.entry_price.toFixed(2)} → {t.exit_price.toFixed(2)} · {human(t.exit_reason)}{t.strategy ? ` · ${strategyLabel(t.strategy)}` : ''}</span>
                  <Pnl cents={t.net_pnl_cents} />
                </button>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}

function Section({ title, children, desc }: { title: string; desc?: string; children: React.ReactNode }) {
  return (
    <Card className="break-inside-avoid print:border-0 print:shadow-none">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {desc && <CardDescription>{desc}</CardDescription>}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  )
}

function Rows({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <dl className="divide-y text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="flex items-center justify-between gap-4 py-2 first:pt-0 last:pb-0">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="text-right font-medium tabular-nums">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

/** The 30-day report. On screen it shows what no other page has (the AI against
 * the strategy alone, signals, rejections, data quality); full adds the
 * headline numbers and charts from Performance, for a report that stands alone. */
function Final({ r, stored, storedAt, full }: { r: FinalReport; stored: boolean; storedAt?: string; full: boolean }) {
  const st = r.stats
  const sess = r.session
  return (
    <div className="space-y-6" id="final-report">
      <div className="space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-lg font-semibold tracking-tight">{sess.name || 'Simulation'}: {r.complete ? 'final report' : 'interim report'}</h2>
          <Badge variant="outline">SIMULATION</Badge>
          {!r.complete && <Badge variant="secondary">Session still {sess.status}</Badge>}
        </div>
        <p className="text-muted-foreground text-sm">
          {exchangeTime(sess.started_at)} to {sess.continuous && !sess.ended_at ? 'now' : exchangeTime(sess.ended_at ?? sess.ends_at)} · {sess.continuous ? 'continuous' : `${sess.duration_days} calendar days`} ·{' '}
          {stored ? `stored ${etShort(storedAt ?? r.generated_at)}` : `computed ${etShort(r.generated_at)}`}
        </p>
      </div>
      {(full || !r.baseline) && <KpiGroup className="md:grid-cols-4">
        <Kpi label="Ending value" value={usd(st.current_equity_cents)} sub={`Started ${usd(st.starting_capital_cents)}`} />
        <Kpi label="Net return" value={<Pnl cents={st.net_pnl_cents} />} sub={pct(st.return_pct)} />
        <Kpi label="Trades" value={st.trades} sub={`${st.wins} won · ${st.losses} lost · ${Math.round(st.win_rate * 100)}%`} />
        <Kpi label="Max drawdown" value={usd(-st.max_drawdown_cents)} sub={`${st.max_drawdown_pct.toFixed(2)}%`} />
      </KpiGroup>}
      {full && st.equity.length > 1 && (
        <Section title="Equity curve">
          <EquityCurve points={st.equity.map((p) => ({ time: p.time, cents: p.equity_cents }))} baselineCents={st.starting_capital_cents} />
        </Section>
      )}
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <div className="space-y-6">
          {full && <Section title="Results">
            <Rows rows={[
              ['Realized P&L', <Pnl key="r" cents={st.realized_pnl_cents} />],
              ['Unrealized P&L', <Pnl key="u" cents={st.unrealized_pnl_cents} />],
              ['Average winning trade', usd(st.avg_win_cents)],
              ['Average losing trade', usd(st.avg_loss_cents)],
              ['Profit factor', st.profit_factor ? st.profit_factor.toFixed(2) : '—'],
              ['Trading costs (fees)', usd(st.fees_cents)],
              ['Estimated slippage', usd(st.slippage_cents)],
              ['Best trade', st.best_trade ? `${st.best_trade.symbol} ${usd(st.best_trade.net_pnl_cents, true)}` : '—'],
              ['Worst trade', st.worst_trade ? `${st.worst_trade.symbol} ${usd(st.worst_trade.net_pnl_cents, true)}` : '—'],
            ]} />
          </Section>}
          <Section title="AI-assisted vs strategy only" desc="Same strategy, limits and costs replayed over the same dates with no AI review.">
            {r.baseline ? (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead />
                    <TableHead className="text-right">With AI (actual)</TableHead>
                    <TableHead className="text-right">Strategy only</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow><TableCell>Net P&amp;L</TableCell><TableCell className="text-right"><Pnl cents={st.net_pnl_cents} /></TableCell><TableCell className="text-right"><Pnl cents={r.baseline.net_pnl_cents} /></TableCell></TableRow>
                  <TableRow><TableCell>Return</TableCell><TableCell className="text-right tabular-nums">{pct(st.return_pct)}</TableCell><TableCell className="text-right tabular-nums">{pct(r.baseline.return_pct)}</TableCell></TableRow>
                  <TableRow><TableCell>Trades</TableCell><TableCell className="text-right tabular-nums">{st.trades}</TableCell><TableCell className="text-right tabular-nums">{r.baseline.trades}</TableCell></TableRow>
                  <TableRow><TableCell>Win rate</TableCell><TableCell className="text-right tabular-nums">{Math.round(st.win_rate * 100)}%</TableCell><TableCell className="text-right tabular-nums">{Math.round(r.baseline.win_rate * 100)}%</TableCell></TableRow>
                  <TableRow><TableCell>Max drawdown</TableCell><TableCell className="text-right tabular-nums">{usd(-st.max_drawdown_cents)}</TableCell><TableCell className="text-right tabular-nums">{usd(-r.baseline.max_drawdown_cents)}</TableCell></TableRow>
                </TableBody>
              </Table>
            ) : (
              <p className="text-muted-foreground text-sm">
                {r.baseline_error ? `Comparison unavailable: ${r.baseline_error}` : 'Generate the report to run the strategy-only comparison (it replays stored bars and takes a minute).'}
              </p>
            )}
            <div className="mt-4" />
            <Rows rows={[
              ['AI analyses (invalid)', `${r.ai.analyses} (${r.ai.invalid})`],
              ['Entries vetoed by AI', String(r.ai.vetoes)],
              ['Trades the AI approved', `${r.ai.approved_trades} · ${r.ai.approved_trades_wins} won · ${usd(r.ai.approved_trades_pnl_cents, true)}`],
              ...(r.ai.models ?? []).map((m): [string, string] => [m.model, `${Math.round(m.valid_rate * 100)}% valid · ${Math.round(m.avg_latency_ms)} ms · ${m.buys} BUY`]),
            ]} />
          </Section>
        </div>
        <div className="space-y-6">
          <Section title="Signals">
            <Rows rows={[
              ['Configurations used', (r.strategy.strategies ?? []).join(', ') || '—'],
              ['Entry / exit signals', `${r.strategy.entry_signals} / ${r.strategy.exit_signals}`],
              ...Object.entries(r.strategy.signal_outcomes).map(([k, v]): [string, string] => [`· ${human(k)}`, String(v)]),
            ]} />
          </Section>
          <Section title="Risk">
            <Rows rows={[
              ['Rejected entries', String(r.risk.rejections)],
              ...Object.entries(r.risk.rejections_by_rule).map(([k, v]): [string, string] => [`· ${human(k)}`, String(v)]),
              ['Days halted by the loss limit', String(r.risk.halted_days)],
              ['Shutdown events', String(r.risk.halts.length)],
            ]} />
          </Section>
        </div>
      </div>
      {full && r.strategy.by_strategy && r.strategy.by_strategy.length > 0 && (
        <Section title="Results by strategy" desc="Signals and closed trades per strategy. All entries went through the same risk engine and, when enabled, the same AI review.">
          <StrategyResultsTable rows={r.strategy.by_strategy} signals />
        </Section>
      )}
      {full && st.days.length > 0 && (
        <Section title="Daily performance">
          <DailyPnlChart days={st.days} height={180} />
        </Section>
      )}
      <Section title="Market data quality and limitations">
        <ul className="list-disc space-y-1.5 pl-5 text-sm">
          {r.data_quality.notes.map((n) => <li key={n}>{n}</li>)}
        </ul>
      </Section>
      <Alert>
        <FileText />
        <AlertTitle>Read this before drawing conclusions</AlertTitle>
        <AlertDescription>
          <ul className="list-disc space-y-1 pl-4">
            {r.disclaimers.map((d) => <li key={d}>{d}</li>)}
          </ul>
        </AlertDescription>
      </Alert>
    </div>
  )
}

export function ReportsPage() {
  const [session, setSession] = useState('')
  const wanted = useHashParams().get('tab') ?? ''
  const tab = ['final', 'daily', 'monthly'].includes(wanted) ? wanted : 'final'
  const [full, setFull] = useState(false)
  const loadDaily = useMemo(() => (s: AbortSignal) => getDailyReports(session, s), [session])
  const loadFinal = useMemo(() => (s: AbortSignal) => getFinalReport(session, s), [session])
  const daily = usePolling(loadDaily, 60_000)
  const final = usePolling(loadFinal, 30_000)
  const [tokenState] = useApiToken()
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const sessId = final.kind === 'ready' ? final.data.report.session.id : ''

  // Printed pages stand alone, so they always carry the full report.
  useEffect(() => {
    const before = () => flushSync(() => setFull(true))
    window.addEventListener('beforeprint', before)
    return () => window.removeEventListener('beforeprint', before)
  }, [])
  const print = () => {
    flushSync(() => setFull(true))
    // Two frames let the charts draw before the dialog freezes the page.
    requestAnimationFrame(() => requestAnimationFrame(() => window.print()))
  }

  const generate = async () => {
    setBusy(true)
    setMsg('')
    try {
      await generateFinalReport(session || sessId, tokenOf(tokenState))
      setMsg('Generating. The strategy-only comparison replays history, so this can take a minute; the report refreshes by itself.')
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  if (final.kind === 'error' && final.message.includes('404'))
    return (
      <div className="space-y-6">
        <Alert><AlertTitle>No simulation yet</AlertTitle><AlertDescription>Reports appear once a simulation has started.</AlertDescription></Alert>
        <MonthlyReports />
      </div>
    )

  return (
    <Tabs value={tab} onValueChange={(v) => navigate(`/reports?tab=${v}`)} className="gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3 print:hidden">
        <TabsList>
          <TabsTrigger value="final">30-day report</TabsTrigger>
          <TabsTrigger value="daily">Daily summaries</TabsTrigger>
          <TabsTrigger value="monthly">Monthly</TabsTrigger>
        </TabsList>
        <div className="flex flex-wrap items-center gap-2">
          {tab !== 'monthly' && <SessionPicker value={session} onChange={setSession} />}
          {tab === 'final' && (
            <>
              <Button variant="ghost" size="sm" aria-pressed={full} onClick={() => setFull(!full)}>
                {full ? <ChevronsDownUp /> : <ChevronsUpDown />} {full ? 'Short report' : 'Full report'}
              </Button>
              <Button variant="outline" size="sm" onClick={generate} disabled={busy || !tokenOf(tokenState) || !sessId}>
                {busy ? <Loader2 className="animate-spin" /> : <RefreshCw />} Generate with comparison
              </Button>
              <Button variant="outline" size="sm" onClick={print}>
                <Printer /> Print / PDF
              </Button>
            </>
          )}
          {tab === 'daily' && (
            <Button variant="outline" size="sm" asChild>
              <a href={exportUrl('daily.csv', session || sessId)}><Download /> Daily CSV</a>
            </Button>
          )}
        </div>
      </div>
      {msg && <p className="text-muted-foreground text-sm print:hidden">{msg}</p>}
      <TabsContent value="final">
        {final.kind === 'loading' && <Skeleton className="h-96" />}
        {final.kind === 'error' && <p className="text-muted-foreground text-sm">{friendlyError(final.message)}</p>}
        {final.kind === 'ready' && <Final r={final.data.report} stored={final.data.stored} storedAt={final.data.stored_at} full={full} />}
      </TabsContent>
      <TabsContent value="daily" className="space-y-4">
        {daily.kind === 'loading' && <Skeleton className="h-64" />}
        {daily.kind === 'ready' &&
          (daily.data.days.length === 0 ? (
            <Card><CardContent><Empty>Daily summaries appear after the first trading day closes.</Empty></CardContent></Card>
          ) : (
            <div className="grid gap-4 lg:grid-cols-2">
              {daily.data.days.map((d) => <DayCard key={d.date} d={d} />)}
            </div>
          ))}
      </TabsContent>
      <TabsContent value="monthly">
        <MonthlyReports />
      </TabsContent>
    </Tabs>
  )
}
