import { CalendarClock, ExternalLink, Loader2, Newspaper, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { ago, etShort } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { cn } from '@/lib/utils'
import { getNews, getSymbolNews, refreshNews } from '@/services/marketContext'
import type { NewsArticle, NewsFlags, SymbolNews } from '@/types/marketContext'

export const HEURISTIC_NOTE = 'Earnings are detected from headlines: Alpaca offers no earnings calendar.'

/** Earnings / major-news badges; renders nothing when there is nothing to flag. */
export function NewsFlagBadges({ flags, className }: { flags?: NewsFlags; className?: string }) {
  if (!flags || !(flags.earnings_today || flags.earnings_soon || flags.major_news)) return null
  const why = flags.reasons.join('\n')
  return (
    <span className={cn('inline-flex flex-wrap items-center gap-1 font-sans', className)} title={`${why}\n${HEURISTIC_NOTE}`}>
      {flags.earnings_today && <Badge variant="warning"><CalendarClock /> Earnings today</Badge>}
      {flags.earnings_soon && <Badge variant="outline"><CalendarClock /> Earnings soon</Badge>}
      {flags.major_news && <Badge variant="secondary"><Newspaper /> Major news</Badge>}
    </span>
  )
}

const safeUrl = (u: string) => (u.startsWith('https://') ? u : undefined)

export function HeadlineList({ articles, empty = 'No headlines in the lookback window.' }: { articles: NewsArticle[]; empty?: string }) {
  if (articles.length === 0) return <p className="text-muted-foreground text-sm">{empty}</p>
  return (
    <ul className="divide-y" aria-label="Headlines">
      {articles.map((a) => {
        const href = safeUrl(a.url)
        return (
          <li key={a.id} className="py-2.5 first:pt-0 last:pb-0">
            {href ? (
              <a href={href} target="_blank" rel="noopener noreferrer" className="group text-sm leading-snug font-medium hover:underline">
                {a.headline}
                <ExternalLink className="text-muted-foreground ml-1 inline size-3 opacity-0 group-hover:opacity-100" aria-hidden />
              </a>
            ) : (
              <p className="text-sm leading-snug font-medium">{a.headline}</p>
            )}
            <p className="text-muted-foreground mt-0.5 text-xs">
              {etShort(a.created_at)} ET · <span className="capitalize">{a.source}</span>
              {a.symbols.length > 1 && <span className="font-mono"> · {a.symbols.slice(0, 5).join(' ')}</span>}
            </p>
          </li>
        )
      })}
    </ul>
  )
}

function Status({ n }: { n: SymbolNews }) {
  if (n.error) return <>Last fetch failed {ago(n.fetched_at)}: {n.error}</>
  return <>{n.fetched_at ? `Fetched ${ago(n.fetched_at)}` : 'Not fetched yet'}</>
}

/** Headlines for one symbol (Journal, symbol views). */
export function SymbolNewsCard({ symbol, title = 'Recent headlines' }: { symbol: string; title?: string }) {
  const load = useMemo(() => (s: AbortSignal) => getSymbolNews(symbol, s, 8), [symbol])
  const news = usePolling(load, 120_000)
  return (
    <Card data-testid="symbol-news">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Newspaper className="size-4" /> {title}</CardTitle>
        <CardDescription>
          {news.kind === 'ready' ? <><span className="font-mono">{symbol}</span> · <Status n={news.data} /> · cached, not as of the trade</> : symbol}
        </CardDescription>
        {news.kind === 'ready' && <CardAction><NewsFlagBadges flags={news.data.flags} /></CardAction>}
      </CardHeader>
      <CardContent>
        {news.kind === 'loading' && <Skeleton className="h-24 w-full" />}
        {news.kind === 'error' && <p className="text-muted-foreground text-sm">News unavailable: {news.message}</p>}
        {news.kind === 'ready' && <HeadlineList articles={news.data.articles} />}
      </CardContent>
    </Card>
  )
}

/** Scanner page: flags per watched symbol and the selected symbol's headlines. */
export function NewsPanel({ initial }: { initial?: string }) {
  const news = usePolling(getNews, 60_000)
  const [picked, setPicked] = useState<string | undefined>(initial)
  const [token] = useApiToken()
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')

  if (news.kind === 'loading') return <Skeleton className="h-64 w-full" />
  if (news.kind === 'error')
    return (
      <Alert>
        <AlertTitle>News unavailable</AlertTitle>
        <AlertDescription>{news.message}</AlertDescription>
      </Alert>
    )
  const { symbols, available, config } = news.data
  const flagged = symbols.filter((s) => s.flags.earnings_today || s.flags.major_news || s.flags.earnings_soon)
  const selected = symbols.find((s) => s.symbol === picked) ?? flagged[0] ?? symbols[0]
  const refresh = async () => {
    setBusy(true)
    setMsg('')
    try {
      const r = await refreshNews(tokenOf(token))
      rememberManualToken(token)
      setMsg(r.errors.length ? r.errors[0] : `Fetched ${r.fetched} headlines`)
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card data-testid="news-panel">
      <CardHeader>
        <CardTitle>News and earnings</CardTitle>
        <CardDescription>
          {!config.enabled
            ? 'News filter is off in Risk & controls.'
            : `Alpaca headlines from the last ${config.lookback_hours} h, refreshed every ${config.refresh_minutes} min. ${config.skip_earnings_day ? 'New entries skip earnings days.' : 'Earnings days are flagged only.'} ${HEURISTIC_NOTE}`}
        </CardDescription>
        <CardAction className="flex items-center gap-2">
          {msg && <span className="text-muted-foreground hidden text-xs md:inline">{msg}</span>}
          <Button size="sm" variant="outline" onClick={refresh} disabled={busy || !available || !tokenOf(token) || !config.enabled}
            title={available ? 'Fetch headlines now' : 'News needs Alpaca API keys in .env'}>
            {busy ? <Loader2 className="animate-spin" /> : <RefreshCw />} Refresh
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {!available && (
          <p className="text-muted-foreground mb-4 text-sm">No news source: add Alpaca API keys to .env. Entries are never blocked for missing news.</p>
        )}
        {symbols.length === 0 ? (
          <p className="text-muted-foreground text-sm">No watched symbols.</p>
        ) : (
          <div className="grid gap-6 md:grid-cols-[14rem_1fr]">
            <ul className="space-y-1" aria-label="Watched symbols">
              {symbols.map((s) => (
                <li key={s.symbol}>
                  <button type="button" onClick={() => setPicked(s.symbol)} aria-current={s.symbol === selected?.symbol ? 'true' : undefined}
                    className={cn('hover:bg-muted/60 flex w-full flex-col items-start gap-1 rounded-md px-2.5 py-2 text-left', s.symbol === selected?.symbol && 'bg-muted')}>
                    <span className="flex w-full items-baseline justify-between gap-2">
                      <span className="font-mono text-sm font-semibold">{s.symbol}</span>
                      <span className="text-muted-foreground text-xs tabular-nums">{s.flags.count_24h} in 24h</span>
                    </span>
                    <NewsFlagBadges flags={s.flags} />
                  </button>
                </li>
              ))}
            </ul>
            {selected && (
              <div className="min-w-0 space-y-3">
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <h3 className="font-mono text-base font-semibold">{selected.symbol}</h3>
                  <span className="text-muted-foreground text-xs"><Status n={selected} /></span>
                </div>
                {selected.flags.reasons.length > 0 && (
                  <ul className="bg-muted/50 space-y-1 rounded-md px-3 py-2 text-xs">
                    {selected.flags.reasons.map((r) => <li key={r}>{r}</li>)}
                  </ul>
                )}
                <HeadlineList articles={selected.articles} />
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
