import { ArrowRight, OctagonPause, ShieldAlert } from 'lucide-react'

import { EquityChart } from '@/components/EquityChart'
import { KpiStrip, PositionsList, RiskEventsList, TradesTable } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { PollView, friendlyError } from '@/components/LoadState'
import { usePolling } from '@/hooks/usePolling'
import { AutopilotBanner } from '@/pages/AutopilotPage'
import { exchangeTime } from '@/lib/format'
import { getRiskEvents, getSimulation, getTrades } from '@/services/api'

/** Rows shown here before the full page takes over. */
const RECENT = 5

const More = ({ href, children }: { href: string; children: string }) => (
  <a href={href} className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-xs font-medium">
    {children} <ArrowRight className="size-3" aria-hidden />
  </a>
)

export function OverviewPage() {
  const sim = usePolling(getSimulation, 10_000)
  const trades = usePolling(getTrades, 10_000)
  const events = usePolling(getRiskEvents, 10_000)
  const v = sim.kind === 'ready' ? sim.data : undefined

  return (
    <div className="space-y-6">
      {sim.kind === 'loading' && <Skeleton className="h-24 w-full" />}
      {sim.kind === 'error' && (
        <Alert variant="destructive">
          <AlertTitle>Backend unavailable</AlertTitle>
          <AlertDescription>{friendlyError(sim.message)}</AlertDescription>
        </Alert>
      )}
      {v && !v.session && (
        <Alert>
          <AlertTitle>No simulation yet</AlertTitle>
          <AlertDescription>
            <p>
              Start one from{' '}
              <a href="#/controls" className="text-foreground font-medium underline underline-offset-4">
                Risk &amp; controls
              </a>{' '}
              (or run <code className="font-mono">make sim-start</code>). It runs for 30 calendar days with $1,000 of virtual cash.
            </p>
          </AlertDescription>
        </Alert>
      )}
      {v?.day?.halted && (
        <Alert variant="destructive">
          <ShieldAlert />
          <AlertTitle>Trading halted for today</AlertTitle>
          <AlertDescription>{v.day.halt_reason}</AlertDescription>
        </Alert>
      )}
      {v?.session?.status === 'paused' && (
        <Alert variant="warning">
          <OctagonPause />
          <AlertTitle>Paused: no new entries</AlertTitle>
          <AlertDescription>{v.session.notes || 'Open positions are still managed.'}</AlertDescription>
        </Alert>
      )}
      <AutopilotBanner />
      {v?.session && <KpiStrip v={v} />}
      <div className="grid gap-6 xl:grid-cols-3">
        <div className="min-w-0 xl:col-span-2"><EquityChart /></div>
        {v?.session && (
          <Card>
            <CardHeader>
              <CardTitle>Open positions</CardTitle>
              <CardDescription>
                {v.session.continuous ? 'Continuous session: no planned end.' : `Session ends ${exchangeTime(v.session.ends_at)}.`} Everything is sold before the close.
              </CardDescription>
              <CardAction><More href="#/trading">All</More></CardAction>
            </CardHeader>
            <CardContent>
              <PositionsList items={v.valuation?.positions ?? []} />
            </CardContent>
          </Card>
        )}
      </div>
      <div className="grid gap-6 xl:grid-cols-3">
        <Card className="min-w-0 xl:col-span-2">
          <CardHeader>
            <CardTitle>Recent trades</CardTitle>
            <CardAction><More href="#/journal">Trade journal</More></CardAction>
          </CardHeader>
          <CardContent><PollView state={trades} what="recent trades" skeleton="h-20">{(d) => <TradesTable items={d.trades.slice(0, RECENT)} />}</PollView></CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>Risk events</CardTitle>
            <CardAction><More href="#/activity">Activity log</More></CardAction>
          </CardHeader>
          <CardContent><PollView state={events} what="risk events" skeleton="h-20">{(d) => <RiskEventsList items={d.events.slice(0, RECENT)} />}</PollView></CardContent>
        </Card>
      </div>
    </div>
  )
}
