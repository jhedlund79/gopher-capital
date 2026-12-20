import { AreaSeries, createChart, type UTCTimestamp } from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { getPortfolio } from '@/services/api'
import type { Snapshot } from '@/types/api'

function Chart({ snapshots }: { snapshots: Snapshot[] }) {
  const el = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const chart = createChart(el.current, chartOptions(220))
    const series = chart.addSeries(AreaSeries, {
      lineColor: g.line, topColor: `${g.line}33`, bottomColor: `${g.line}00`, lineWidth: 2,
      priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
    })
    // One point per second at most (the chart needs strictly increasing times).
    const seen = new Set<number>()
    const data = snapshots
      .map((s) => ({ time: Math.floor(new Date(s.taken_at).getTime() / 1000) as UTCTimestamp, value: s.equity_cents / 100 }))
      .filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
    series.setData(data)
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [snapshots])
  return <div ref={el} className="h-[220px] w-full" data-testid="equity-chart" />
}

export function EquityChart({ pollMs = 30_000 }: { pollMs?: number }) {
  const p = usePolling(getPortfolio, pollMs)
  return (
    <Card className="md:col-span-2">
      <CardHeader>
        <CardTitle>Equity</CardTitle>
        <CardDescription>Account value from portfolio snapshots (every 5 minutes and after each fill).</CardDescription>
      </CardHeader>
      <CardContent>
        {p.kind === 'loading' && <Skeleton className="h-[220px] w-full" />}
        {p.kind === 'error' && <p className="text-muted-foreground text-sm">{p.message}</p>}
        {p.kind === 'ready' &&
          (p.data.snapshots.length < 2 ? (
            <p className="text-muted-foreground text-sm">Not enough snapshots yet. The curve appears once the simulation has run a little.</p>
          ) : (
            <Chart snapshots={p.data.snapshots} />
          ))}
      </CardContent>
    </Card>
  )
}
