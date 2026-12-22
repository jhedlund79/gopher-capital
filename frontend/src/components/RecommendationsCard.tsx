import { Check, CircleHelp, Minus, Wallet, X } from 'lucide-react'

import { Empty } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { navigate } from '@/hooks/useHashRoute'
import { longDay, sessionDay, signedPct } from '@/lib/format'
import type { RecommendationCheck, Recommendation, Recommendations } from '@/types/longterm'

const ICON = { for: Check, neutral: Minus, against: X, unknown: CircleHelp } as const
const WORD = { for: 'Speaks for it', neutral: 'Neutral', against: 'Speaks against it', unknown: 'Not known' } as const
const NAME = { ranking: 'Price', method: 'Ranking test', record: 'Past picks', news: 'News' } as const

const paperTrade = (symbols: string[]) => navigate(`/portfolios?buy=${symbols.join(',')}`)

function CheckLine({ c }: { c: RecommendationCheck }) {
  const Icon = ICON[c.state]
  return (
    <li className="flex gap-2 text-sm">
      <Icon className={`mt-0.5 size-4 shrink-0 ${c.state === 'against' ? 'text-destructive' : c.state === 'for' ? '' : 'text-muted-foreground'}`} aria-label={WORD[c.state]} />
      <span className="min-w-0">
        <span className="font-medium">{NAME[c.name]}:</span> <span className="text-muted-foreground">{c.detail}</span>
      </span>
    </li>
  )
}

function Item({ x }: { x: Recommendation }) {
  const buy = x.action === 'buy'
  return (
    <li className="grid gap-3 py-4 first:pt-0 last:pb-0 sm:grid-cols-[8rem_minmax(0,1fr)_auto]" data-testid={`rec-${x.symbol}`}>
      <div className="flex items-center gap-3 sm:flex-col sm:items-start sm:gap-1">
        <span className="font-mono text-lg font-semibold">{x.symbol}</span>
        <Badge variant={buy ? 'default' : 'outline'}>{buy ? 'Buy' : 'Watch'}</Badge>
        <span className="text-muted-foreground text-sm tabular-nums">${x.close.toFixed(2)}</span>
      </div>
      <ul className="space-y-1.5">{x.checks.map((c) => <CheckLine key={c.name} c={c} />)}</ul>
      <Button variant="outline" size="sm" className="justify-self-start" aria-label={`Paper trade ${x.symbol}`} onClick={() => paperTrade([x.symbol])}>
        <Wallet /> Paper trade
      </Button>
    </li>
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
                <TableCell className={`text-right tabular-nums ${c.days && c.return > c.benchmark_return ? 'font-semibold' : ''}`}>{c.days ? signedPct(c.return) : '—'}</TableCell>
                <TableCell className="text-right tabular-nums">{c.benchmark} {c.days ? signedPct(c.benchmark_return) : '—'}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** Buy or watch for every top-ranked stock, with the reasons (D-071). */
export function RecommendationsCard({ r, benchmark }: { r: Recommendations | null; benchmark: string }) {
  const buys = r?.items.filter((x) => x.action === 'buy').map((x) => x.symbol) ?? []
  const h = r?.horizon
  return (
    <Card data-testid="recommendations">
      <CardHeader>
        <CardTitle>Buy recommendations</CardTitle>
        <CardDescription>
          {r
            ? `${buys.length} to buy, ${r.items.length - buys.length} to watch, from prices to ${sessionDay(r.as_of)}. Meant to be held for about 6 months.`
            : 'Refresh the ranking to get recommendations. The first time also tests the ranking on 5 years of prices.'}
        </CardDescription>
        {buys.length > 1 && (
          <CardAction><Button onClick={() => paperTrade(buys)}><Wallet /> Paper trade all {buys.length}</Button></CardAction>
        )}
      </CardHeader>
      {r && (
        <CardContent className="space-y-5">
          {r.stale && <p className="text-sm font-medium">This ranking is more than 10 days old, so nothing is marked Buy. Refresh it first.</p>}
          <div className="space-y-2 rounded-lg border p-4" data-testid="rec-method">
            <ul><CheckLine c={r.method} /></ul>
            {h && h.picks > 0 && (
              <p className="text-muted-foreground pl-6 text-sm">
                {Math.round(h.beat_benchmark * 100)}% of past picks beat {benchmark} and {Math.round(h.lost * 100)}% lost money. The test covers {h.starts} monthly starts, but only about {h.separate} separate 6-month periods.
              </p>
            )}
            {r.method.state !== 'for' && <p className="pl-6 text-sm font-medium">Until the ranking passes this test, nothing is marked Buy.</p>}
          </div>
          {r.items.length ? <ul className="divide-y">{r.items.map((x) => <Item key={x.symbol} x={x} />)}</ul> : <Empty>No stock qualifies right now.</Empty>}
          {r.owned.length > 0 && (
            <p className="text-muted-foreground text-sm">{r.owned.join(', ')} also ranks at the top, but you already own it. See “Stocks you own” below.</p>
          )}
          <TrackRecord r={r} />
          <p className="text-muted-foreground text-xs">
            The past-price test leaves the news out and only knows companies that are large today, so its returns look better than they would have been. That is why the ranking must also beat the average stock on the same list. The recorded Buy calls are the only test that includes the news.
          </p>
        </CardContent>
      )}
    </Card>
  )
}
