import { ChevronLeft, ChevronRight, CircleAlert } from 'lucide-react'

import { friendlyError } from '@/components/LoadState'
import { Empty } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { longDay, signedPct, tone } from '@/lib/format'
import { getScoreboard } from '@/services/scoreboard'
import type { ScoreRow, ScoreSection, ScoreVerdict } from '@/types/scoreboard'

const VERDICTS: Record<ScoreVerdict, [string, 'success' | 'danger' | 'warning' | 'outline']> = {
  ahead: ['Better than luck', 'success'],
  behind: ['Worse than bad luck', 'danger'],
  unclear: ['Could be luck', 'outline'],
  flattered: ['Test looks too good', 'warning'],
  same: ['Same as the S&P 500', 'outline'],
  early: ['Too early', 'outline'],
  unknown: ['No comparison', 'outline'],
}

const HOME: Record<ScoreRow['kind'], [label: string, run: string, test: string]> = {
  trading: ['Trading run', '#/performance?tab=run', '#/daily?tab=backtest'],
  daily: ['Daily rule', '#/daily?tab=paper', '#/daily?tab=backtest'],
  portfolio: ['Paper portfolio', '#/portfolios', '#/portfolios'],
  longterm: ['Long-term picks', '#/longterm?tab=portfolio', '#/longterm?tab=backtest'],
}

const points = (x: number) => signedPct(x).replace('%', ' pts')

/** A chance in words that never claims certainty. */
const chance = (p: number) => (p < 0.01 ? 'under 1%' : `${Math.round(p * 100)}%`)

/** Where the lead lies against the range luck alone reaches. */
function LuckBand({ r, reach }: { r: ScoreRow; reach: number }) {
  if (r.lead === undefined || r.luck_low === undefined || r.luck_high === undefined) return null
  const at = (x: number) => 50 + (Math.max(-reach, Math.min(reach, x)) / reach) * 50
  const off = Math.abs(r.lead) > reach
  const Off = r.lead < 0 ? ChevronLeft : ChevronRight
  return (
    <div className="relative h-6 min-w-40" role="img" title={`Luck alone: ${points(r.luck_low)} to ${points(r.luck_high)}`}
      aria-label={`Difference ${points(r.lead)}; luck alone reaches ${points(r.luck_low)} to ${points(r.luck_high)}`}>
      <span className="bg-border absolute inset-x-0 top-1/2 h-px" />
      <span className="bg-muted-foreground/30 absolute inset-y-1.5 rounded-sm" style={{ left: `${at(r.luck_low)}%`, width: `${at(r.luck_high) - at(r.luck_low)}%` }} />
      <span className="bg-muted-foreground absolute inset-y-0.5 left-1/2 w-px" />
      {off ? (
        <Off className={`text-info absolute top-1 size-4 ${r.lead < 0 ? 'left-0' : 'right-0'}`} aria-hidden />
      ) : (
        <span className="bg-info ring-card absolute top-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2" style={{ left: `${at(r.lead)}%` }} />
      )}
    </div>
  )
}

function Row({ r, reach }: { r: ScoreRow; reach: number }) {
  const [kind, run, test] = HOME[r.kind]
  const isTest = r.status === 'test'
  const [label, variant] = VERDICTS[r.verdict]
  const verdict = <Badge variant={variant}>{r.verdict === 'unclear' && (r.lead ?? 0) < 0 ? 'Could be bad luck' : label}</Badge>
  const days = `${longDay(r.from)} to ${longDay(r.to)}`
  return (
    <TableRow data-testid={`score-${r.id}`}>
      <TableCell className="min-w-36 align-top whitespace-normal sm:min-w-44">
        <a href={isTest ? test : run} className="font-medium underline-offset-4 hover:underline">{r.name}</a>
        <span className="text-muted-foreground block text-xs">
          {isTest ? days : `${kind}, ${r.status}${r.ends ? ` until ${longDay(r.ends)}` : ''} · ${r.returns} trading ${r.returns === 1 ? 'day' : 'days'} to ${longDay(r.to)}`}
        </span>
        {r.note && <span className="text-muted-foreground block text-xs">{r.note}</span>}
        <span className="mt-1.5 block sm:hidden">{verdict}</span>
      </TableCell>
      <TableCell className="text-right align-top whitespace-normal tabular-nums">
        {signedPct(r.return)}
        {r.per_year && <span className="text-muted-foreground block text-xs">a year</span>}
        {r.before_data !== undefined && <span className="text-muted-foreground block text-xs">{signedPct(r.before_data)} without data cost</span>}
      </TableCell>
      <TableCell className="text-muted-foreground hidden text-right align-top tabular-nums sm:table-cell">{r.benchmark === undefined ? '—' : signedPct(r.benchmark)}</TableCell>
      <TableCell className={`text-right align-top font-medium tabular-nums ${tone(r.lead)}`}>{r.lead === undefined ? '—' : points(r.lead)}</TableCell>
      <TableCell className="hidden w-1/4 align-top lg:table-cell"><LuckBand r={r} reach={reach} /></TableCell>
      <TableCell className="hidden min-w-44 align-top whitespace-normal sm:table-cell">
        {verdict}
        {r.luck !== undefined && r.lead !== undefined && (
          <span className="text-muted-foreground mt-1 block text-xs">
            Without any skill, {chance(r.luck)} chance of doing this {r.lead < 0 ? 'badly' : 'well'}{r.luck_before_data ? ', data cost left out' : ''}
          </span>
        )}
      </TableCell>
    </TableRow>
  )
}

const link = 'underline underline-offset-4'

/** Which tests the table lacks and where to run them. */
function MissingTests({ rows }: { rows: ScoreRow[] }) {
  const has = (kind: ScoreRow['kind']) => rows.some((r) => r.kind === kind)
  const daily = <a className={link} href="#/daily?tab=backtest">Daily strategy</a>
  const missing = [
    !has('daily') && <li key="daily">Daily rules: run the test on {daily}.</li>,
    !has('trading') && (
      <li key="trading">
        Current trading strategy: run a backtest with today's settings on <a className={link} href="#/backtest">Backtesting</a>, then the test on {daily}.
      </li>
    ),
    !has('longterm') && <li key="longterm">Long-term picks: run the test on <a className={link} href="#/longterm?tab=backtest">Long-term picks</a>.</li>,
  ].filter(Boolean)
  if (missing.length === 0) return null
  return (
    <div className="text-muted-foreground text-sm" data-testid="missing-tests">
      <p>Not tested yet:</p>
      <ul className="list-disc space-y-1 pl-5">{missing}</ul>
    </div>
  )
}

function Section({ id, title, about, s, empty, benchmark, after }: { id: string; title: string; about: string; s: ScoreSection; empty: string; benchmark: string; after?: React.ReactNode }) {
  // One scale for the whole table, set by the luck ranges: a single ruinous
  // result would otherwise squeeze every other row into a dot.
  const ranges = s.rows.flatMap((r) => (r.luck_low === undefined || r.luck_high === undefined ? [] : [-r.luck_low, r.luck_high]))
  const reach = Math.max(0.001, ...ranges) * 1.3
  return (
    <Card data-testid={id}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{about}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {s.rows.length === 0 ? (
          <Empty>{empty}</Empty>
        ) : (
          <>
            <p className="font-medium">{s.headline}</p>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Strategy</TableHead>
                  <TableHead className="text-right">After costs</TableHead>
                  <TableHead className="hidden text-right sm:table-cell">{benchmark}</TableHead>
                  <TableHead className="text-right">Difference</TableHead>
                  <TableHead className="hidden lg:table-cell">
                    <span className="flex justify-between"><span>Behind</span><span>Ahead</span></span>
                  </TableHead>
                  <TableHead className="hidden sm:table-cell">Luck?</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>{s.rows.map((r) => <Row key={r.id} r={r} reach={reach} />)}</TableBody>
            </Table>
          </>
        )}
        {after}
        {!!s.left_out && (
          <p className="text-muted-foreground text-xs">
            Left out: {s.left_out} trading {s.left_out === 1 ? 'run' : 'runs'} stopped within a few days.
          </p>
        )}
      </CardContent>
    </Card>
  )
}

/** Every strategy next to the S&P 500, and how much of it luck explains (D-078). */
export function ScoreboardView() {
  const board = usePolling(getScoreboard, 60_000)
  if (board.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (board.kind === 'error')
    return (
      <Alert>
        <AlertTitle>Could not load the scoreboard</AlertTitle>
        <AlertDescription>{friendlyError(board.message)}</AlertDescription>
      </Alert>
    )
  const b = board.data
  return (
    <>
      <Alert>
        <CircleAlert />
        <AlertTitle className="line-clamp-none">30 days is too short to prove that a strategy works</AlertTitle>
        <AlertDescription>
          A month shows whether a strategy runs as planned and what it costs. It covers one kind of market, and a good month is often luck. Give
          the long tests below more weight, and treat even a clear lead after 30 days as a reason to keep testing with virtual money.
        </AlertDescription>
      </Alert>
      <Section id="score-runs" title="Runs going forward" benchmark={b.benchmark} s={b.runs} empty="No run has a closing value yet."
        about={`Each run next to the same money held in ${b.benchmark}, the fund that holds the S&P 500, over the same days.`} />
      <Section id="score-tests" title="Tests on past prices" benchmark={b.benchmark} s={b.tests}
        about="The same strategies over the longest history tested so far."
        empty="No tests yet." after={<MissingTests rows={b.tests.rows} />} />
      <div className="text-muted-foreground space-y-1.5 text-xs">
        <p className="hidden lg:block">
          The gray bar is where a strategy without any skill ends up 9 times out of 10, given how much its results jump around. The blue dot is the
          actual difference; an arrow means it is off the scale. Inside the bar, luck explains the result.
        </p>
        <p>
          Luck is judged after {b.min_returns} trading days. Costs are spread, slippage, fees and, for the trading strategy, its share of the real-time market data real money needs. Taxes are left out.
          The luck estimate is approximate, and it cannot see that a strategy was picked because it did well before.
        </p>
      </div>
    </>
  )
}
