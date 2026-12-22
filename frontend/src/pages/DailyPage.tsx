import { CircleAlert, CircleX, FlaskConical, Loader2, Wallet } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { CompareChart, type CompareSeries } from '@/components/CompareChart'
import { Disclaimer } from '@/components/Disclaimer'
import { PageTabs } from '@/components/PageTabs'
import { friendlyError } from '@/components/LoadState'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useKept } from '@/hooks/useKept'
import { usePolling } from '@/hooks/usePolling'
import { ago, longDay, sessionDay, signedPct, tone, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { getDaily, runDailyBacktest, startDailyPaper, stopDailyPaper } from '@/services/daily'
import type { DailyBacktest, DailyPaper, DailyRule, DailyRuleResult, DailyView } from '@/types/daily'
import type { LiveEventType } from '@/types/api'

const NO_EVENTS: readonly LiveEventType[] = []
const at = (d: string) => `${d}T21:00:00Z`
const VERDICTS = { beat: 'Beat SPY', calmer: 'Calmer, earned less', mixed: 'Ahead, maybe luck', worse: 'Did worse' } as const

function RuleDetail({ r }: { r: DailyRuleResult }) {
  return (
    <div className="space-y-3 rounded-lg border p-4" data-testid={`rule-${r.id}`}>
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="font-semibold">{r.name}</h3>
        <Badge variant={r.verdict === 'beat' ? 'success' : 'outline'}>{VERDICTS[r.verdict]}</Badge>
      </div>
      <p className="text-muted-foreground text-sm">{r.description}</p>
      <p className="text-sm">{r.verdict_text}</p>
      <p className="text-muted-foreground text-xs">
        {r.trades} completed trades, {r.wins} won · invested {Math.round(r.in_market * 100)}% of days · {usd(r.costs_cents)} trading costs
      </p>
    </div>
  )
}

/** Every rule against the benchmark, half by half and year by year, in one table. */
function Periods({ b }: { b: DailyBacktest }) {
  const label = (r: DailyRuleResult, i: number) => (i < r.halves.length ? (i === 0 ? 'First half' : 'Second half') : r.years[i - r.halves.length].label)
  const of = (r: DailyRuleResult) => [...r.halves, ...r.years]
  const first = b.rules[0]
  if (!first) return null
  return (
    <Table data-testid="daily-periods">
      <TableHeader>
        <TableRow>
          <TableHead>Period</TableHead>
          {b.rules.map((r) => <TableHead key={r.id} className="text-right">{r.name}</TableHead>)}
          <TableHead className="text-right">Hold {b.benchmark}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {of(first).map((p, i) => (
          <TableRow key={label(first, i)} className={i === first.halves.length ? 'border-t-2' : ''}>
            <TableCell>{label(first, i)}</TableCell>
            {b.rules.map((r) => {
              const x = of(r)[i]
              return <TableCell key={r.id} className={`text-right tabular-nums ${x && x.rule > x.benchmark ? 'text-positive font-medium' : ''}`}>{x ? signedPct(x.rule) : '—'}</TableCell>
            })}
            <TableCell className="text-muted-foreground text-right tabular-nums">{signedPct(p.benchmark)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function SameDates({ b, symbols }: { b: DailyBacktest; symbols?: string[] }) {
  const x = b.intraday
  if (!x)
    return (
      <p className="text-muted-foreground text-sm">
        No saved backtest of the current strategy with today&apos;s settings to compare with. Run one on the Backtesting page on exactly{' '}
        {symbols?.length ? <span className="font-mono">{symbols.join(', ')}</span> : 'your own symbols'} (take out any others filled in there), then run this again.
      </p>
    )
  if (x.note || x.benchmark === undefined) return <p className="text-muted-foreground text-sm">{x.note}</p>
  const rows: [string, number, string][] = [
    ['Current strategy, before data cost', x.return, `${x.trades} trades`],
    ['Current strategy, after real-time data', x.return_after_data, `${usd(x.data_cost_cents)} of data on ${usd(x.capital_cents)}`],
    ...b.rules.filter((r) => r.same_dates !== undefined).map((r): [string, number, string] => [r.name, r.same_dates!, 'free data']),
    [`Hold ${b.benchmark}`, x.benchmark, 'free data'],
  ]
  return (
    <div className="space-y-2">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{longDay(x.from)} to {longDay(x.to)}</TableHead>
            <TableHead className="text-right">Return</TableHead>
            <TableHead className="hidden text-right sm:table-cell">Notes</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map(([name, v, note]) => (
            <TableRow key={name}>
              <TableCell className="whitespace-normal">{name}</TableCell>
              <TableCell className={`text-right tabular-nums ${tone(v)}`}>{signedPct(v)}</TableCell>
              <TableCell className="text-muted-foreground hidden text-right text-xs sm:table-cell">{note}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <p className="text-muted-foreground text-xs">
        From your longest saved backtest of the current strategy ({x.sessions} trading days, without the AI review). A short stretch shows costs well, and skill poorly.
      </p>
    </div>
  )
}

function BacktestCard({ b, symbols, busy, onRun }: { b: DailyBacktest | null; symbols?: string[]; busy: boolean; onRun: () => void }) {
  const series = useMemo<CompareSeries[]>(
    () =>
      b
        ? [
            ...b.rules.map((r) => ({ key: r.id, label: r.name, points: r.curve.map((p) => ({ time: at(p.date), equity_cents: p.value_cents })) })),
            { key: 'bench', label: `Hold ${b.benchmark}`, points: b.benchmark_curve.map((p) => ({ time: at(p.date), equity_cents: p.value_cents })), benchmark: true },
          ]
        : [],
    [b],
  )
  const row = (name: string, s: DailyBacktest['benchmark_stats'], final: number) => (
    <TableRow key={name}>
      <TableCell className="font-medium whitespace-normal">{name}</TableCell>
      <TableCell className="text-right tabular-nums">{signedPct(s.cagr)}</TableCell>
      <TableCell className="text-right tabular-nums">{signedPct(-s.max_drawdown)}</TableCell>
      <TableCell className="hidden text-right tabular-nums sm:table-cell">{s.sharpe.toFixed(2)}</TableCell>
      <TableCell className="text-right tabular-nums">{usd(final)}</TableCell>
    </TableRow>
  )
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <FlaskConical className="size-4" aria-hidden /> Would it have worked?
        </CardTitle>
        <CardDescription>
          {b
            ? `${longDay(b.from)} to ${longDay(b.to)} · ${usd(b.capital_cents)} start · run ${ago(b.ran_at)}`
            : 'Replays three published rules over all the free daily history Alpaca has, next to holding SPY.'}
        </CardDescription>
        <CardAction>
          <Button variant="outline" disabled={busy} onClick={onRun}>Run backtest</Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-6">
        {!b ? (
          <Empty>No backtest yet. It takes a few seconds.</Empty>
        ) : (
          <>
            {b.note && <p className="text-muted-foreground text-xs">{b.note}</p>}
            <Table data-testid="daily-summary">
              <TableHeader>
                <TableRow>
                  <TableHead>Strategy</TableHead>
                  <TableHead className="text-right">Per year</TableHead>
                  <TableHead className="text-right">Worst drop</TableHead>
                  <TableHead className="hidden text-right sm:table-cell" title="Return per unit of up and down; higher is better">Sharpe</TableHead>
                  <TableHead className="text-right">{usd(b.capital_cents)} became</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {b.rules.map((r) => row(r.name, r.stats, r.final_cents))}
                {row(`Hold ${b.benchmark}`, b.benchmark_stats, b.benchmark_final_cents)}
              </TableBody>
            </Table>
            <CompareChart series={series} baselineCents={b.capital_cents} height={300} />
            <section className="space-y-2">
              <h3 className="font-semibold">Against the current strategy</h3>
              <SameDates b={b} symbols={symbols} />
            </section>
            <div className="grid gap-4 xl:grid-cols-3">
              {b.rules.map((r) => <RuleDetail key={r.id} r={r} />)}
            </div>
            <section className="space-y-2">
              <h3 className="font-semibold">Period by period</h3>
              <p className="text-muted-foreground text-sm">Green where a rule beat {b.benchmark}.</p>
              <Periods b={b} />
            </section>
            <Alert>
              <CircleAlert />
              <AlertTitle>Read these before trusting the numbers</AlertTitle>
              <AlertDescription>
                <ul className="list-disc space-y-1 pl-4">{b.caveats.map((c) => <li key={c}>{c}</li>)}</ul>
              </AlertDescription>
            </Alert>
          </>
        )}
      </CardContent>
    </Card>
  )
}

function StartForm({ rules, replace, busy, onStart }: { rules: DailyRule[]; replace: boolean; busy: boolean; onStart: (rule: string, cents: number, replace: boolean) => void }) {
  const [rule, setRule] = useState(rules[0]?.id ?? '')
  const [capital, setCapital] = useState('1000')
  const cents = Math.round(Number(capital) * 100)
  const bad = !Number.isFinite(cents) || cents < 10_000 || cents > 100_000_000
  const button = (
    <Button disabled={busy || bad} onClick={replace ? undefined : () => onStart(rule, cents, false)}>
      {replace ? 'Start a new one' : 'Start paper run'}
    </Button>
  )
  return (
    <div className="flex flex-wrap items-end gap-3">
      <div className="space-y-1.5">
        <Label htmlFor="daily-rule">Rule</Label>
        <Select value={rule} onValueChange={setRule}>
          <SelectTrigger id="daily-rule" className="w-56"><SelectValue /></SelectTrigger>
          <SelectContent>{rules.map((r) => <SelectItem key={r.id} value={r.id}>{r.name}</SelectItem>)}</SelectContent>
        </Select>
      </div>
      <div className="space-y-1.5">
        <Label htmlFor="daily-capital">Virtual money ($)</Label>
        <Input id="daily-capital" className="w-32" inputMode="decimal" value={capital} onChange={(e) => setCapital(e.target.value)} />
      </div>
      {replace ? (
        <Dialog>
          <DialogTrigger asChild>{button}</DialogTrigger>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Replace the stopped paper run?</DialogTitle>
              <DialogDescription>Its history is deleted and a new one starts from {usd(cents)}.</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
              <DialogClose asChild><Button onClick={() => onStart(rule, cents, true)}>Replace it</Button></DialogClose>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : button}
    </div>
  )
}

function PaperCard({ p, v, busy, onStart, onStop }: { p: DailyPaper | null; v: DailyView; busy: boolean; onStart: (rule: string, cents: number, replace: boolean) => void; onStop: () => void }) {
  const series = useMemo<CompareSeries[]>(
    () =>
      p && p.points.length > 1
        ? [
            { key: 'p', label: 'Paper run', points: p.points.map((x) => ({ time: at(x.date), equity_cents: x.value_cents })) },
            { key: 'b', label: `Hold ${v.benchmark}`, points: p.points.map((x) => ({ time: at(x.date), equity_cents: x.benchmark_cents })), benchmark: true },
          ]
        : [],
    [p, v.benchmark],
  )
  const last = p?.points.at(-1)
  const name = v.rules.find((r) => r.id === p?.rule)?.name
  const held = p?.positions.map((x) => x.symbol) ?? []
  const change = p?.pending && [...p.pending.hold].sort().join() !== [...held].sort().join()
  return (
    <Card data-testid="daily-paper">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Wallet className="size-4" aria-hidden /> Paper run{name && <span className="text-muted-foreground font-normal">{name}</span>}
        </CardTitle>
        <CardDescription>
          Follows one rule forward with virtual money: it decides in the evening or early morning and trades at the next open. It keeps its own books, separate from the 30-day run, and places no orders.
        </CardDescription>
        {p && (
          <CardAction className="flex items-center gap-2">
            <Badge variant={p.active ? 'success' : 'outline'}>{p.active ? 'Running' : 'Stopped'}</Badge>
            {p.active && (
              <Dialog>
                <DialogTrigger asChild><Button variant="outline" size="sm" disabled={busy}>Stop</Button></DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>Stop the paper run?</DialogTitle>
                    <DialogDescription>Its history stays, but it cannot be resumed. You can start a new one.</DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
                    <DialogClose asChild><Button onClick={onStop}>Stop it</Button></DialogClose>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            )}
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-5">
        {p && (
          <>
            <KpiGroup className="lg:grid-cols-4">
              <Kpi label="Value" value={usd(last?.value_cents ?? p.capital_cents)} sub={`started with ${usd(p.capital_cents)}`} />
              <Kpi label="Return" value={<span className={tone((last?.value_cents ?? p.capital_cents) - p.capital_cents)}>{signedPct((last?.value_cents ?? p.capital_cents) / p.capital_cents - 1)}</span>}
                sub={`${v.benchmark} ${signedPct((last?.benchmark_cents ?? p.capital_cents) / p.capital_cents - 1)}`} />
              <Kpi label="Completed trades" value={p.trades.length} sub={`${p.trades.filter((t) => t.pnl_cents > 0).length} won`} />
              <Kpi label="Trading costs" value={usd(p.costs_cents)} sub={`${p.points.length} trading day${p.points.length === 1 ? '' : 's'}`} />
            </KpiGroup>
            {p.active && !p.last_date && <Empty>The first decision is made after 5 PM or before 8 AM New York time.</Empty>}
            {p.missed > 0 && (
              <p className="text-muted-foreground text-sm">
                {p.missed} trading day{p.missed === 1 ? '' : 's'} had no decision in time, because the app was off or prices came late. The holdings simply stayed.
              </p>
            )}
            {p.pending && change && (
              <p className="text-sm" data-testid="daily-pending">
                At the next open it will hold: <span className="font-mono">{p.pending.hold.length ? p.pending.hold.join(', ') : 'only cash'}</span>
              </p>
            )}
            {series.length > 0 && <CompareChart series={series} baselineCents={p.capital_cents} height={260} />}
            {p.last_date && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Holding</TableHead>
                    <TableHead>Bought</TableHead>
                    <TableHead className="text-right">Value</TableHead>
                    <TableHead className="text-right">Change</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {p.positions.map((x) => (
                    <TableRow key={x.symbol}>
                      <TableCell className="font-mono font-semibold">{x.symbol}</TableCell>
                      <TableCell>{sessionDay(x.since)}</TableCell>
                      <TableCell className="text-right tabular-nums">{usd(x.value_cents)}</TableCell>
                      <TableCell className={`text-right tabular-nums ${tone(x.value_cents - x.paid_cents)}`}>{signedPct(x.paid_cents ? x.value_cents / x.paid_cents - 1 : 0)}</TableCell>
                    </TableRow>
                  ))}
                  <TableRow>
                    <TableCell className="text-muted-foreground" colSpan={2}>Cash</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(p.cash_cents)}</TableCell>
                    <TableCell />
                  </TableRow>
                </TableBody>
              </Table>
            )}
            {p.trades.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Recent trades</TableHead>
                    <TableHead>Bought</TableHead>
                    <TableHead>Sold</TableHead>
                    <TableHead className="text-right">Result</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {[...p.trades].reverse().slice(0, 10).map((t) => (
                    <TableRow key={`${t.symbol}-${t.bought}`}>
                      <TableCell className="font-mono font-semibold">{t.symbol}</TableCell>
                      <TableCell>{sessionDay(t.bought)}</TableCell>
                      <TableCell>{sessionDay(t.sold)}</TableCell>
                      <TableCell className="text-right"><Pnl cents={t.pnl_cents} /></TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </>
        )}
        {(!p || !p.active) && <StartForm rules={v.rules} replace={p !== null} busy={busy} onStart={onStart} />}
      </CardContent>
    </Card>
  )
}

export function DailyPage() {
  const [n, setN] = useState(0)
  const [token, setToken] = useApiToken()
  const [msg, setMsg] = useState('')
  const load = useCallback((sig: AbortSignal) => getDaily(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const { data: v, error } = useKept(usePolling(load, 4_000, NO_EVENTS))
  if (!v && !error) return <Skeleton className="h-96 w-full" />
  if (!v)
    return (
      <Alert variant="destructive">
        <CircleX />
        <AlertTitle>Daily strategy unavailable</AlertTitle>
        <AlertDescription>{friendlyError(error)}</AlertDescription>
      </Alert>
    )
  const act = async (fn: () => Promise<unknown>) => {
    setMsg('')
    try {
      await fn()
      rememberManualToken(token)
      setN((x) => x + 1)
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    }
  }
  const running = v.status.running
  const busy = running || !v.available || !tokenOf(token)
  const failed = msg || v.status.last_error
  return (
    <div className="space-y-6">
      <Disclaimer title="Virtual money, free data.">
        These rules look at closing prices once a day, so they do not need the real-time feed{v.backtest?.monthly_data_cents ? ` (${usd(v.backtest.monthly_data_cents)} a month)` : ''}. SPY is the fund that holds the S&amp;P 500. They place no orders and do not touch the 30-day run.
      </Disclaimer>
      {error && (
        <Alert>
          <CircleAlert />
          <AlertTitle>Not updated</AlertTitle>
          <AlertDescription>{friendlyError(error)}</AlertDescription>
        </Alert>
      )}
      {!v.available && (
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>Alpaca keys needed</AlertTitle>
          <AlertDescription>Daily prices come from Alpaca. Add the keys to .env and restart.</AlertDescription>
        </Alert>
      )}
      {(running || failed) && (
        <Alert variant={running ? 'default' : 'destructive'} data-testid="daily-status">
          {running ? <Loader2 className="animate-spin" /> : <CircleX />}
          <AlertTitle>{running ? (v.status.kind === 'backtest' ? 'Backtest running' : 'Updating the paper run') : 'That did not work'}</AlertTitle>
          {!running && <AlertDescription>{friendlyError(failed ?? '')}</AlertDescription>}
        </Alert>
      )}
      <PageTabs
        fallback={v.paper?.active ? 'paper' : 'backtest'}
        tabs={[
          {
            value: 'backtest', label: 'Backtest',
            content: <BacktestCard b={v.backtest} symbols={v.symbols} busy={busy} onRun={() => void act(() => runDailyBacktest(tokenOf(token)))} />,
          },
          {
            value: 'paper', label: 'Paper run', content: (
              <PaperCard p={v.paper} v={v} busy={busy}
                onStart={(rule, cents, replace) => void act(() => startDailyPaper(rule, cents, replace, tokenOf(token)))}
                onStop={() => void act(() => stopDailyPaper(tokenOf(token)))} />
            ),
          },
        ]}
      />
      <ApiTokenField state={token} onChange={setToken} />
    </div>
  )
}
