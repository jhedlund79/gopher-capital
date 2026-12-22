import { Check, ChevronDown, CircleHelp, Minus, Wallet, X } from 'lucide-react'
import { Fragment, useState, type ReactNode } from 'react'

import { Empty } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { navigate } from '@/hooks/useHashRoute'
import { ago, longDay, sessionDay, signedPct, tone } from '@/lib/format'
import type { LongtermCandidate, LongtermRanking, NewsScore, RecommendationCheck, Recommendation, Recommendations } from '@/types/longterm'

const ICON = { for: Check, neutral: Minus, against: X, unknown: CircleHelp } as const
const WORD = { for: 'Speaks for it', neutral: 'Neutral', against: 'Speaks against it', unknown: 'Not known' } as const
const NAME = { ranking: 'Price', method: 'Ranking test', record: 'Past picks', news: 'News' } as const

const paperTrade = (symbols: string[]) => navigate(`/portfolios?buy=${symbols.join(',')}`)

function CheckLine({ c }: { c: RecommendationCheck }) {
  const Icon = ICON[c.state]
  return (
    <li className="flex gap-2 text-sm">
      <Icon className={`mt-0.5 size-4 shrink-0 ${c.state === 'against' ? 'text-negative' : c.state === 'for' ? 'text-positive' : 'text-muted-foreground'}`} aria-label={WORD[c.state]} />
      <span className="min-w-0">
        <span className="font-medium">{NAME[c.name]}:</span> <span className="text-muted-foreground">{c.detail}</span>
      </span>
    </li>
  )
}

/** The one line that decides it: what speaks against a Watch, what the news adds to a Buy. */
const why = (x: Recommendation) =>
  (x.action === 'watch' ? x.checks.find((c) => c.state === 'against') ?? x.checks.find((c) => c.state !== 'for') : undefined)
  ?? x.checks.find((c) => c.name === 'news') ?? x.checks[0]

interface Pick {
  symbol: string
  close?: number
  rec?: Recommendation
  c?: LongtermCandidate
}

function PickRow({ p, open, onToggle }: { p: Pick; open: boolean; onToggle: () => void }) {
  const { rec, c } = p
  const buy = rec?.action === 'buy'
  const reason = rec && why(rec)
  const num = 'hidden text-right tabular-nums lg:table-cell'
  return (
    <Fragment>
      <TableRow className="cursor-pointer" onClick={onToggle} data-testid={`${rec ? 'rec' : 'pick'}-${p.symbol}`}>
        <TableCell>
          <button type="button" aria-expanded={open} className="flex items-center gap-1.5 text-left">
            <span>
              <span className="block font-mono font-semibold">{p.symbol}</span>
              {p.close !== undefined && <span className="text-muted-foreground block text-xs tabular-nums">${p.close.toFixed(2)}</span>}
            </span>
            <ChevronDown className={`size-3.5 opacity-50 transition-transform ${open ? 'rotate-180' : ''}`} aria-hidden />
          </button>
        </TableCell>
        <TableCell>
          {rec ? <Badge variant={buy ? 'success' : 'outline'}>{buy ? 'Buy' : 'Watch'}</Badge> : <span className="text-muted-foreground text-xs">No call</span>}
        </TableCell>
        <TableCell className="text-muted-foreground hidden max-w-md text-xs whitespace-normal md:table-cell">
          {reason && <span className="line-clamp-2">{NAME[reason.name]}: {reason.detail}</span>}
        </TableCell>
        <TableCell className={`text-right tabular-nums ${tone(c?.factors.momentum_12_1)}`}>{c ? signedPct(c.factors.momentum_12_1, 0) : '—'}</TableCell>
        <TableCell className={num}>{c ? signedPct(c.factors.trend, 0) : '—'}</TableCell>
        <TableCell className={num}>{c ? `${Math.round(c.factors.volatility * 100)}%` : '—'}</TableCell>
        <TableCell className="hidden sm:table-cell"><NewsBadge n={c?.news} /></TableCell>
        <TableCell className="w-0 text-right">
          <Button variant="ghost" size="sm" aria-label={`Paper trade ${p.symbol}`} title="Paper trade" onClick={(e) => (e.stopPropagation(), paperTrade([p.symbol]))}>
            <Wallet />
          </Button>
        </TableCell>
      </TableRow>
      {open && (
        <TableRow className="hover:bg-transparent">
          <TableCell colSpan={8} className="space-y-3 pb-4 whitespace-normal">
            {rec && <ul className="space-y-1.5">{rec.checks.map((x) => <CheckLine key={x.name} c={x} />)}</ul>}
            {c && <PickDetails c={c} />}
          </TableCell>
        </TableRow>
      )}
    </Fragment>
  )
}

/** Reasons and headlines behind one ranked stock. */
export function PickDetails({ c }: { c: LongtermCandidate }) {
  const headlines = c.news?.headlines ?? []
  return (
    <div className="grid gap-4 md:grid-cols-2">
      <div className="space-y-1">
        <div className="text-xs font-medium">Rank {c.rank || '—'}, score {c.score.toFixed(2)}, worst drop in a year {Math.round(Math.abs(c.factors.max_drawdown) * 100)}%</div>
        <ul className="text-muted-foreground list-disc space-y-0.5 pl-4 text-xs">{c.reasons.map((r) => <li key={r}>{r}</li>)}</ul>
      </div>
      {headlines.length > 0 && (
        <div className="space-y-1">
          <div className="text-xs font-medium">Headlines the AI read</div>
          <ul className="text-muted-foreground space-y-0.5 text-xs">{headlines.slice(0, 6).map((h) => <li key={h}>“{h}”</li>)}</ul>
        </div>
      )}
    </div>
  )
}

/** AI news read in words. */
export function NewsBadge({ n }: { n?: NewsScore }) {
  if (!n) return <span className="text-muted-foreground text-xs">not checked</span>
  if (n.error) return <span className="text-muted-foreground text-xs" title={n.error}>not scored</span>
  const label = n.red_flag ? 'Red flag' : n.score >= 0.3 ? 'Positive' : n.score <= -0.3 ? 'Negative' : 'Neutral'
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge variant={n.red_flag ? 'danger' : n.score >= 0.3 ? 'success' : n.score <= -0.3 ? 'warning' : 'outline'} className="cursor-default">
          {label} {n.score !== 0 && <span className="tabular-nums opacity-80">{n.score > 0 ? '+' : ''}{n.score.toFixed(1)}</span>}
        </Badge>
      </TooltipTrigger>
      <TooltipContent className="max-w-xs">{n.summary || 'No summary'}</TooltipContent>
    </Tooltip>
  )
}

function TrackRecord({ r }: { r: Recommendations }) {
  const t = r.track
  if (!t.calls) return null
  // Calls keep the benchmark they were made against.
  const bench = [...new Set(r.calls.map((c) => c.benchmark))].join('/') || 'the benchmark'
  return (
    <Collapsible className="space-y-3 border-t pt-4" data-testid="rec-track">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 flex-1 text-sm">
          <span className="font-medium">Results so far: </span>
          <span className="text-muted-foreground">
            {t.followed
              ? `${t.followed} of ${t.calls} Buy calls have results. On average ${signedPct(t.return)}, ${bench} ${signedPct(t.benchmark)} over the same days; ${t.beat} ahead of it. ${t.finished} finished their 6 months.`
              : `${t.calls} Buy call${t.calls === 1 ? '' : 's'} recorded. Results start at the next market close.`}
          </span>
        </div>
        <CollapsibleTrigger asChild><Button variant="ghost" size="sm">Every call</Button></CollapsibleTrigger>
      </div>
      <CollapsibleContent>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Stock</TableHead>
              <TableHead>Recommended</TableHead>
              <TableHead className="text-right">Days</TableHead>
              <TableHead className="text-right">Result</TableHead>
              <TableHead className="text-right">Same days in</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {r.calls.map((c) => (
              <TableRow key={`${c.symbol}-${c.made_at}`}>
                <TableCell className="font-mono font-semibold">{c.symbol}</TableCell>
                <TableCell>{longDay(c.signal_date)}</TableCell>
                <TableCell className="text-right tabular-nums">{c.days}{c.done ? ' (done)' : ''}</TableCell>
                <TableCell className={`text-right tabular-nums ${c.days ? tone(c.return) : ''}`}>{c.days ? signedPct(c.return) : '—'}</TableCell>
                <TableCell className="text-right tabular-nums">{c.benchmark} {c.days ? signedPct(c.benchmark_return) : '—'}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** The top-ranked stocks in one table: the call, the numbers behind it and,
 * opened, every check and headline (D-071, D-074). */
export function RecommendationsCard({ r, ranking, benchmark, topN, aiReady, action }: {
  r: Recommendations | null
  ranking: LongtermRanking | null
  benchmark: string
  topN: number
  aiReady: boolean
  /** Refresh button, owned by the page. */
  action: ReactNode
}) {
  const [open, setOpen] = useState('')
  const buys = r?.items.filter((x) => x.action === 'buy').map((x) => x.symbol) ?? []
  const h = r?.horizon
  const bySymbol = new Map([...(ranking?.all ?? []), ...(ranking?.top ?? [])].map((c) => [c.symbol, c]))
  const called = new Set(r?.items.map((x) => x.symbol))
  const rows: Pick[] = [
    ...(r?.items ?? []).map((x) => ({ symbol: x.symbol, close: x.close, rec: x, c: bySymbol.get(x.symbol) })),
    // Ranked at the top without a call: already owned, or no recommendations yet.
    ...(ranking?.top ?? []).filter((c) => !called.has(c.symbol)).map((c) => ({ symbol: c.symbol, close: c.factors.close, c })),
  ]
  return (
    <Card data-testid="recommendations">
      <CardHeader>
        <CardTitle>Top {topN} long-term picks</CardTitle>
        <CardDescription className="space-y-1">
          <span className="block">
            {r
              ? `${buys.length} to buy, ${r.items.length - buys.length} to watch, from prices to ${sessionDay(r.as_of)}. Meant to be held for about 6 months.`
              : 'Refresh the ranking to get recommendations. The first time also tests the ranking on 5 years of prices.'}
          </span>
          {ranking && (
            <span className="block text-xs">
              Refreshed {ago(ranking.generated_at)} · {ranking.eligible} of {ranking.all?.length ?? 0} stocks qualified · SPY {signedPct(ranking.benchmark_return_1y)} over the past year
              {ranking.news_used ? ` · news read for ${ranking.news_checked} stocks${ranking.news_errors ? ` (${ranking.news_errors} not scored)` : ''}` : ' · news not used'}
            </span>
          )}
        </CardDescription>
        <CardAction className="flex flex-wrap justify-end gap-2">
          {action}
          {buys.length > 1 && <Button onClick={() => paperTrade(buys)}><Wallet /> Paper trade all {buys.length}</Button>}
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-5">
        {ranking?.note && <p className="text-muted-foreground text-xs">{ranking.note}</p>}
        {!aiReady && <p className="text-muted-foreground text-xs">Local AI is not configured, so news is shown unscored.</p>}
        {r?.stale && <p className="text-warning text-sm font-medium">This ranking is more than 10 days old, so nothing is marked Buy. Refresh it first.</p>}
        {rows.length ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Stock</TableHead>
                <TableHead>Call</TableHead>
                <TableHead className="hidden md:table-cell">Why</TableHead>
                <TableHead className="text-right">12 months</TableHead>
                <TableHead className="hidden text-right lg:table-cell" title="Distance from the 200-day average">vs 200-day</TableHead>
                <TableHead className="hidden text-right lg:table-cell">Volatility</TableHead>
                <TableHead className="hidden sm:table-cell" title="Scored by the local AI">News</TableHead>
                <TableHead><span className="sr-only">Paper trade</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((p) => <PickRow key={p.symbol} p={p} open={open === p.symbol} onToggle={() => setOpen(open === p.symbol ? '' : p.symbol)} />)}
            </TableBody>
          </Table>
        ) : (
          <Empty>{ranking ? 'No stock qualifies right now.' : 'Refresh the ranking to build the list (takes a few minutes with news).'}</Empty>
        )}
        {r && (
          <>
            {r.owned.length > 0 && (
              <p className="text-muted-foreground text-sm">{r.owned.join(', ')} also ranks at the top, but you already own it. See “Stocks you own” below.</p>
            )}
            <div className="bg-muted/30 space-y-2 rounded-lg border p-4" data-testid="rec-method">
              <ul><CheckLine c={r.method} /></ul>
              {h && h.picks > 0 && (
                <p className="text-muted-foreground pl-6 text-sm">
                  {Math.round(h.beat_benchmark * 100)}% of past picks beat {benchmark} and {Math.round(h.lost * 100)}% lost money. The test covers {h.starts} monthly starts, but only about {h.separate} separate 6-month periods.
                </p>
              )}
              {r.method.state !== 'for' && <p className="pl-6 text-sm font-medium">Until the ranking passes this test, nothing is marked Buy.</p>}
              <p className="text-muted-foreground pl-6 text-xs">
                The past-price test leaves the news out and only knows companies that are large today, so its returns look better than they would have been. That is why the ranking must also beat the average stock on the same list. The recorded Buy calls are the only test that includes the news.
              </p>
            </div>
            <TrackRecord r={r} />
          </>
        )}
      </CardContent>
    </Card>
  )
}
