import { CircleAlert, Clock, Info, RefreshCw } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { ago, exchangeTime } from '@/lib/format'
import { getMarketStatus } from '@/services/api'

const MARKET_EVENTS = ['market.sync'] as const

export function MarketPanel({ pollMs = 15_000 }: { pollMs?: number }) {
  const state = usePolling(getMarketStatus, pollMs, MARKET_EVENTS)

  return (
    <Card>
      <CardHeader>
        <CardTitle>Market data</CardTitle>
        <CardDescription>US equities · NYSE calendar</CardDescription>
        {state.kind === 'ready' && (
          <CardAction>
            {!state.data.market.calendar_known ? (
              <Badge variant="outline">Calendar unknown</Badge>
            ) : state.data.market.is_open ? (
              <Badge variant="success">Market open</Badge>
            ) : (
              <Badge variant="outline">Market closed</Badge>
            )}
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {state.kind === 'loading' && <Skeleton className="h-32 w-full" />}
        {state.kind === 'error' && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>Market status unavailable</AlertTitle>
            <AlertDescription>{friendlyError(state.message)}</AlertDescription>
          </Alert>
        )}
        {state.kind === 'ready' && <MarketDetails s={state.data} />}
      </CardContent>
    </Card>
  )
}

function MarketDetails({ s }: { s: import('@/types/api').MarketStatus }) {
  const m = s.market
  return (
    <>
      {!s.provider_configured && (
        <Alert>
          <Info />
          <AlertTitle>Alpaca keys not configured</AlertTitle>
          <AlertDescription>Set ALPACA_API_KEY and ALPACA_SECRET_KEY in .env to fetch market data.</AlertDescription>
        </Alert>
      )}
      <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
        {m.is_open ? (
          <>
            <dt className="text-muted-foreground flex items-center gap-2">
              <Clock className="size-4" /> Closes
            </dt>
            <dd>
              {exchangeTime(m.next_close)}
              {m.early_close && <span className="ml-2 font-semibold">(early close)</span>}
            </dd>
          </>
        ) : (
          <>
            <dt className="text-muted-foreground flex items-center gap-2">
              <Clock className="size-4" /> Next open
            </dt>
            <dd>{exchangeTime(m.next_open)}</dd>
          </>
        )}
        <dt className="text-muted-foreground">Live feed</dt>
        <dd className="uppercase">{s.feed}</dd>
        {s.history_feed && (
          <>
            <dt className="text-muted-foreground">History feed</dt>
            <dd>
              <span className="uppercase">{s.history_feed}</span>
              <span className="text-muted-foreground"> · backtests</span>
            </dd>
          </>
        )}
        <dt className="text-muted-foreground">Bars</dt>
        <dd>{s.timeframe}</dd>
        <dt className="text-muted-foreground">Universe</dt>
        <dd>
          {s.symbols.length} symbol{s.symbols.length === 1 ? '' : 's'}
          <span className="text-muted-foreground"> · edit under <a className="underline underline-offset-4" href="#/settings?tab=stocks">Stocks</a></span>
        </dd>
        <dt className="text-muted-foreground flex items-center gap-2">
          <RefreshCw className="size-4" /> Last sync
        </dt>
        <dd>
          {s.polling_enabled ? ago(s.last_sync?.finished_at) : 'Polling off'}
          {s.last_sync && !s.last_sync.ok && <span className="ml-2 font-semibold">with errors</span>}
        </dd>
      </dl>
      {(s.limitations.length > 0 || s.history_note) && (
        <>
          <Separator />
          <div className="text-muted-foreground space-y-1 text-xs">
            <p className="text-foreground font-medium">{s.feed === 'iex' ? 'Data limitations' : 'Data sources'}</p>
            <ul className="list-disc space-y-1 pl-4">
              {s.limitations.map((l) => (
                <li key={l}>{l}</li>
              ))}
              {s.history_note && <li>{s.history_note}</li>}
            </ul>
            {s.feed === 'iex' && (
              <p className="pt-1">
                For full-market live data, subscribe to Alpaca Algo Trader Plus, set <code className="font-mono">ALPACA_DATA_FEED=sip</code> in .env and
                restart.
              </p>
            )}
          </div>
        </>
      )}
    </>
  )
}
