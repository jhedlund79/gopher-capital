import { ChevronDown, CircleAlert, CircleX, FlaskConical, Loader2, Newspaper, RefreshCw, ShieldAlert } from 'lucide-react'
import { Fragment, useCallback, useMemo, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { CompareChart, type CompareSeries } from '@/components/CompareChart'
import { LongtermPortfolioCard } from '@/components/LongtermPortfolioCard'
import { friendlyError } from '@/components/LoadState'
import { RecommendationsCard } from '@/components/RecommendationsCard'
import { Empty, Kpi } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { usePolling } from '@/hooks/usePolling'
import { ago, sessionDay } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken, type TokenState } from '@/lib/token'
import { backtestLongterm, getLongterm, refreshLongterm, saveLongtermConfig, startLongtermPortfolio, stopLongtermPortfolio } from '@/services/longterm'
import type { LongtermBacktest, LongtermCandidate, LongtermConfig, LongtermHolding, LongtermView, NewsScore } from '@/types/longterm'
import type { LiveEventType } from '@/types/api'

const NO_EVENTS: readonly LiveEventType[] = []

/** Signed percent, e.g. +12.3%. */
const pct = (x: number, digits = 1) => `${x > 0 ? '+' : x < 0 ? '−' : ''}${Math.abs(x * 100).toFixed(digits)}%`
const yearFmt = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' })
const longDay = (d: string) => (/^\d{4}-\d{2}-\d{2}$/.test(d) ? yearFmt.format(new Date(`${d}T12:00:00Z`)) : d)
const plainPct = (x: number, digits = 0) => `${Math.abs(x * 100).toFixed(digits)}%`

/** AI news read in words (monochrome: weight and wording carry the meaning). */
export function NewsBadge({ n }: { n?: NewsScore }) {
  if (!n) return <span className="text-muted-foreground text-xs">not checked</span>
  if (n.error) return <span className="text-muted-foreground text-xs" title={n.error}>not scored</span>
  const label = n.red_flag ? 'Red flag' : n.score >= 0.3 ? 'Positive' : n.score <= -0.3 ? 'Negative' : 'Neutral'
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge variant={n.red_flag ? 'destructive' : n.score >= 0.3 ? 'default' : 'outline'} className="cursor-default">
          {label} {n.score !== 0 && <span className="tabular-nums opacity-80">{n.score > 0 ? '+' : ''}{n.score.toFixed(1)}</span>}
        </Badge>
      </TooltipTrigger>
      <TooltipContent className="max-w-xs">{n.summary || 'No summary'}</TooltipContent>
    </Tooltip>
  )
}

function Reasons({ c }: { c: LongtermCandidate }) {
  return (
    <ul className="text-muted-foreground list-disc space-y-0.5 pl-4 text-xs">
      {c.reasons.map((r) => (
        <li key={r}>{r}</li>
      ))}
    </ul>
  )
}

function PicksTable({ rows, showExcluded = false }: { rows: LongtermCandidate[]; showExcluded?: boolean }) {
  const [open, setOpen] = useState<string>('')
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-12">#</TableHead>
          <TableHead>Stock</TableHead>
          <TableHead className="text-right">Score</TableHead>
          <TableHead className="text-right">12-month trend</TableHead>
          <TableHead className="hidden text-right md:table-cell">vs 200-day</TableHead>
          <TableHead className="hidden text-right md:table-cell">Volatility</TableHead>
          <TableHead className="hidden text-right lg:table-cell">Worst drop</TableHead>
          <TableHead>{showExcluded ? 'Status' : 'News (local AI)'}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((c) => (
          <Fragment key={c.symbol}>
            <TableRow className="cursor-pointer" onClick={() => setOpen(open === c.symbol ? '' : c.symbol)} data-testid={`pick-${c.symbol}`}>
              <TableCell className="tabular-nums">{c.rank || '—'}</TableCell>
              <TableCell className="font-mono font-semibold">
                <span className="inline-flex items-center gap-1">
                  {c.symbol}
                  <ChevronDown className={`size-3.5 opacity-50 transition-transform ${open === c.symbol ? 'rotate-180' : ''}`} aria-hidden />
                </span>
              </TableCell>
              <TableCell className="text-right tabular-nums">{c.score.toFixed(2)}</TableCell>
              <TableCell className="text-right tabular-nums">{pct(c.factors.momentum_12_1, 0)}</TableCell>
              <TableCell className="hidden text-right tabular-nums md:table-cell">{pct(c.factors.trend, 0)}</TableCell>
              <TableCell className="hidden text-right tabular-nums md:table-cell">{plainPct(c.factors.volatility)}</TableCell>
              <TableCell className="hidden text-right tabular-nums lg:table-cell">{plainPct(c.factors.max_drawdown)}</TableCell>
              <TableCell>{showExcluded && !c.eligible ? <span className="text-muted-foreground text-xs">{c.excluded}</span> : <NewsBadge n={c.news} />}</TableCell>
            </TableRow>
            {open === c.symbol && (
              <TableRow className="hover:bg-transparent">
                <TableCell />
                <TableCell colSpan={7} className="pb-3 whitespace-normal">
                  <Reasons c={c} />
                  {c.news?.headlines && c.news.headlines.length > 0 && (
                    <div className="mt-2 space-y-0.5">
                      <div className="text-xs font-medium">Headlines the AI read</div>
                      <ul className="text-muted-foreground space-y-0.5 text-xs">
                        {c.news.headlines.slice(0, 6).map((h) => (
                          <li key={h}>“{h}”</li>
                        ))}
                      </ul>
                    </div>
                  )}
                </TableCell>
              </TableRow>
            )}
          </Fragment>
        ))}
      </TableBody>
    </Table>
  )
}

function HoldingCard({ h }: { h: LongtermHolding }) {
  return (
    <div className="space-y-3 rounded-lg border p-4" data-testid={`holding-${h.symbol}`}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div className="flex items-baseline gap-3">
          <span className="font-mono text-lg font-semibold">{h.symbol}</span>
          <span className="text-muted-foreground text-sm">${h.factors.close.toFixed(2)}</span>
        </div>
        <div className="flex items-center gap-2">
          {h.in_top && <Badge>In the top list</Badge>}
          <NewsBadge n={h.news} />
        </div>
      </div>
      <p className="text-sm font-medium">{h.standing}</p>
      <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
        <Stat label="12-month trend" value={pct(h.factors.momentum_12_1, 0)} />
        <Stat label="vs 200-day average" value={pct(h.factors.trend, 0)} />
        <Stat label="Volatility" value={plainPct(h.factors.volatility)} />
        <Stat label="Worst drop, 1 year" value={plainPct(h.factors.max_drawdown)} />
      </div>
      <Reasons c={h} />
    </div>
  )
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="text-muted-foreground text-xs">{label}</div>
      <div className="font-semibold tabular-nums">{value}</div>
    </div>
  )
}

function BacktestCard({ bt, busy, onRun }: { bt: LongtermBacktest | null; busy: boolean; onRun: (years: number) => void }) {
  const [years, setYears] = useState('5')
  const series = useMemo<CompareSeries[]>(
    () =>
      bt
        ? [
            { key: 's', label: `Top ${bt.top_n}, monthly`, points: bt.curve.map((p) => ({ time: `${p.date}T21:00:00Z`, equity_cents: Math.round(p.strategy * 100) })) },
            { key: 'b', label: `Hold ${bt.benchmark}`, points: bt.curve.map((p) => ({ time: `${p.date}T21:00:00Z`, equity_cents: Math.round(p.benchmark * 100) })) },
          ]
        : [],
    [bt],
  )
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <FlaskConical className="size-4" aria-hidden /> Would it have worked?
        </CardTitle>
        <CardDescription>
          Replays the price ranking month by month: buy the top list at the close after each month-end, hold a month, repeat. Compared with simply holding SPY.
        </CardDescription>
        <CardAction className="flex items-center gap-2">
          <Select value={years} onValueChange={setYears}>
            <SelectTrigger className="w-28" aria-label="Backtest length">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {['3', '5', '8', '10'].map((y) => (
                <SelectItem key={y} value={y}>
                  {y} years
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button variant="outline" disabled={busy} onClick={() => onRun(Number(years))}>
            Run backtest
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-5">
        {!bt ? (
          <Empty>No backtest yet. Run one to compare the ranking with SPY.</Empty>
        ) : (
          <>
            <div className="text-muted-foreground text-xs">
              {longDay(bt.from)} to {longDay(bt.to)} · top {bt.top_n} · {bt.cost_bps} bps cost per trade · $10,000 start
            </div>
            <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
              <Kpi label="Yearly return" value={pct(bt.strategy.cagr)} sub={`${bt.benchmark} ${pct(bt.benchmark_stats.cagr)}`} />
              <Kpi label="Total return" value={pct(bt.strategy.total_return, 0)} sub={`${bt.benchmark} ${pct(bt.benchmark_stats.total_return, 0)}`} />
              <Kpi label="Worst drop" value={`−${plainPct(bt.strategy.max_drawdown, 1)}`} sub={`${bt.benchmark} −${plainPct(bt.benchmark_stats.max_drawdown, 1)}`} />
              <Kpi label="Months ahead of SPY" value={`${bt.periods_beat} / ${bt.periods}`} sub={`Sharpe ${bt.strategy.sharpe.toFixed(2)} vs ${bt.benchmark_stats.sharpe.toFixed(2)}`} />
            </div>
            <CompareChart series={series} baselineCents={1_000_000} height={300} />
            {bt.years && bt.years.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Year</TableHead>
                    <TableHead className="text-right">Top {bt.top_n}</TableHead>
                    <TableHead className="text-right">{bt.benchmark}</TableHead>
                    <TableHead className="text-right">Difference</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bt.years.map((y) => (
                    <TableRow key={y.year}>
                      <TableCell className="tabular-nums">{y.year}</TableCell>
                      <TableCell className="text-right tabular-nums">{pct(y.strategy)}</TableCell>
                      <TableCell className="text-right tabular-nums">{pct(y.benchmark)}</TableCell>
                      <TableCell className={`text-right tabular-nums ${y.strategy < y.benchmark ? 'font-semibold' : ''}`}>{pct(y.strategy - y.benchmark)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            <Alert>
              <CircleAlert />
              <AlertTitle>Read these before trusting the numbers</AlertTitle>
              <AlertDescription>
                <ul className="list-disc space-y-1 pl-4">
                  {bt.caveats.map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          </>
        )}
      </CardContent>
    </Card>
  )
}

function SettingsCard({ c, token, setToken, onSaved }: { c: LongtermConfig; token: TokenState; setToken: (t: string) => void; onSaved: () => void }) {
  const [topN, setTopN] = useState(String(c.top_n))
  const [holdings, setHoldings] = useState(c.holdings.join(', '))
  const [newsWeight, setNewsWeight] = useState(String(c.news_weight))
  const [uptrend, setUptrend] = useState(c.require_uptrend)
  const [veto, setVeto] = useState(c.news_veto)
  const [auto, setAuto] = useState(!c.no_auto_refresh)
  const [msg, setMsg] = useState('')
  const save = async () => {
    setMsg('')
    try {
      const next: LongtermConfig = {
        ...c,
        top_n: Number(topN),
        holdings: holdings.split(/[\s,]+/).filter(Boolean).map((s) => s.toUpperCase()),
        news_weight: Number(newsWeight),
        require_uptrend: uptrend,
        news_veto: veto,
        no_auto_refresh: !auto,
      }
      await saveLongtermConfig(next, tokenOf(token))
      rememberManualToken(token)
      setMsg('Saved. Refresh the ranking to apply.')
      onSaved()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>Settings</CardTitle>
        <CardDescription>
          Ranks {c.universe.length} large US stocks against {c.benchmark}. Score = 12-month trend (×{c.weights.momentum}) + distance above the 200-day average (×{c.weights.trend}) − volatility (×{c.weights.volatility}) − worst drop (×{c.weights.drawdown}), each compared across the list, plus the AI news nudge.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-3">
          <div className="space-y-1.5">
            <Label htmlFor="lt-topn">List size</Label>
            <Input id="lt-topn" inputMode="numeric" value={topN} onChange={(e) => setTopN(e.target.value)} />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="lt-holdings">Stocks I own (always ranked)</Label>
            <Input id="lt-holdings" value={holdings} onChange={(e) => setHoldings(e.target.value)} placeholder="AXP" />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="lt-news">News weight (0 = off, max 3)</Label>
            <Input id="lt-news" inputMode="decimal" value={newsWeight} onChange={(e) => setNewsWeight(e.target.value)} />
          </div>
        </div>
        <div className="flex flex-wrap gap-6">
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={uptrend} onCheckedChange={setUptrend} /> Skip stocks below their 200-day average
          </label>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={veto} onCheckedChange={setVeto} /> Drop stocks the AI red-flags
          </label>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={auto} onCheckedChange={setAuto} /> Refresh every week, outside trading hours
          </label>
        </div>
        <ApiTokenField state={token} onChange={setToken} />
        <div className="flex items-center gap-3">
          <Button onClick={() => void save()}>Save settings</Button>
          {msg && <span className="text-muted-foreground text-sm">{msg}</span>}
        </div>
      </CardContent>
    </Card>
  )
}

function Body({ v, token, setToken, reload }: { v: LongtermView; token: TokenState; setToken: (t: string) => void; reload: () => void }) {
  const [msg, setMsg] = useState('')
  const r = v.ranking
  const busy = v.status.running
  const act = async (fn: () => Promise<unknown>) => {
    setMsg('')
    try {
      await fn()
      rememberManualToken(token)
      reload()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    }
  }
  const others = (r?.all ?? []).filter((c) => !(r?.top ?? []).some((t) => t.symbol === c.symbol))
  return (
    <div className="space-y-6">
      <Alert>
        <ShieldAlert />
        <AlertTitle>Research only, not financial advice</AlertTitle>
        <AlertDescription>
          A mechanical score from past prices and recent headlines. It does not know your taxes, goals, vesting rules or the rest of your portfolio, and it never places orders.
        </AlertDescription>
      </Alert>
      {!v.available && (
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>Alpaca keys needed</AlertTitle>
          <AlertDescription>Long-term picks read daily price history and news from Alpaca. Add the keys to .env and restart.</AlertDescription>
        </Alert>
      )}
      {(busy || v.status.last_error || msg) && (
        <Alert variant={!busy && (v.status.last_error || msg) ? 'destructive' : 'default'} data-testid="lt-status">
          {busy ? <Loader2 className="animate-spin" /> : <CircleX />}
          <AlertTitle>{busy ? (v.status.kind === 'backtest' ? 'Backtest running' : v.status.kind === 'portfolio' ? 'Updating the paper portfolio' : 'Refreshing the ranking') : 'Last run failed'}</AlertTitle>
          <AlertDescription>{busy ? `${v.status.step ?? ''}…` : friendlyError(msg || v.status.last_error || '')}</AlertDescription>
        </Alert>
      )}

      <RecommendationsCard r={v.recommendations ?? null} benchmark={r?.config.benchmark ?? v.config.benchmark} />

      <Card>
        <CardHeader>
          <CardTitle>Top {v.config.top_n} long-term picks</CardTitle>
          <CardDescription>
            {r ? (
              <>
                Prices to {sessionDay(r.as_of)} · refreshed {ago(r.generated_at)} · {r.eligible} of {r.all?.length ?? 0} stocks qualified · SPY {pct(r.benchmark_return_1y)} over the past year
                {r.news_used ? ` · news read for ${r.news_checked} stocks${r.news_errors ? ` (${r.news_errors} not scored)` : ''}` : ' · news not used'}
              </>
            ) : (
              'No ranking yet.'
            )}
          </CardDescription>
          <CardAction>
            <Button disabled={busy || !v.available} onClick={() => void act(() => refreshLongterm(tokenOf(token)))}>
              <RefreshCw className={busy && v.status.kind === 'ranking' ? 'animate-spin' : ''} /> Refresh ranking
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-3">
          {r?.note && <p className="text-muted-foreground text-xs">{r.note}</p>}
          {!v.ai_ready && (
            <p className="text-muted-foreground flex items-center gap-1.5 text-xs">
              <Newspaper className="size-3.5" aria-hidden /> Local AI is not configured, so news is shown unscored.
            </p>
          )}
          {r?.top?.length ? <PicksTable rows={r.top} /> : <Empty>Refresh the ranking to build the list (takes a few minutes with news).</Empty>}
          {r?.top?.length ? <p className="text-muted-foreground text-xs">Click a row for the reasons and the headlines the AI read.</p> : null}
        </CardContent>
      </Card>

      {r?.holdings && r.holdings.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>Stocks you own</CardTitle>
            <CardDescription>Where your holdings rank this month on the same score. This is information to weigh, not a buy, hold or sell call.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {r.holdings.map((h) => (
              <HoldingCard key={h.symbol} h={h} />
            ))}
          </CardContent>
        </Card>
      )}

      <LongtermPortfolioCard
        p={v.portfolio ?? null}
        busy={busy || !v.available}
        onStart={(cents, replace) => void act(() => startLongtermPortfolio(cents, replace, tokenOf(token)))}
        onStop={() => void act(() => stopLongtermPortfolio(tokenOf(token)))}
      />

      <BacktestCard bt={v.backtest} busy={busy || !v.available} onRun={(y) => void act(() => backtestLongterm(y, tokenOf(token)))} />

      {others.length > 0 && (
        <Collapsible>
          <Card>
            <CardHeader>
              <CardTitle>Full ranking</CardTitle>
              <CardDescription>Every other stock on the list, and why some were left out.</CardDescription>
              <CardAction>
                <CollapsibleTrigger asChild>
                  <Button variant="ghost" size="sm">
                    Show <ChevronDown />
                  </Button>
                </CollapsibleTrigger>
              </CardAction>
            </CardHeader>
            <CollapsibleContent>
              <CardContent>
                <PicksTable rows={others} showExcluded />
              </CardContent>
            </CollapsibleContent>
          </Card>
        </Collapsible>
      )}

      <SettingsCard key={JSON.stringify(v.config)} c={v.config} token={token} setToken={setToken} onSaved={reload} />
    </div>
  )
}

export function LongTermPage() {
  const [n, setN] = useState(0)
  const [token, setToken] = useApiToken()
  const load = useCallback((sig: AbortSignal) => getLongterm(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const st = usePolling(load, 4_000, NO_EVENTS)
  if (st.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (st.kind === 'error')
    return (
      <Alert variant="destructive">
        <CircleX />
        <AlertTitle>Long-term picks unavailable</AlertTitle>
        <AlertDescription>{friendlyError(st.message)}</AlertDescription>
      </Alert>
    )
  return <Body v={st.data} token={token} setToken={setToken} reload={() => setN((x) => x + 1)} />
}
