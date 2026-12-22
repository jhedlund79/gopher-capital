import { createChart, LineSeries, LineStyle, type UTCTimestamp } from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { chartColors, chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'
import { tone, usd } from '@/lib/format'
import { cn } from '@/lib/utils'

export interface CompareSeries {
  key: string
  label: string
  points: { time: string; equity_cents: number }[]
  /** Drawn gray and dashed, e.g. holding SPY. */
  benchmark?: boolean
}

/** Series take chart-1..5 in a fixed order; a benchmark is always gray and
 * dashed, so the same line means the same thing on every page (D-074). The
 * legend repeats label and value, so colour is never the only cue. */
const order = ['c1', 'c2', 'c3', 'c4', 'c5'] as const
const twClass = ['bg-chart-1', 'bg-chart-2', 'bg-chart-3', 'bg-chart-4', 'bg-chart-5']

/** Palette slot per series: benchmarks take none, so they never shift the others. */
const slots = (series: CompareSeries[]) => {
  let n = 0
  return series.map((s) => (s.benchmark ? -1 : n++ % order.length))
}

const toData = (pts: CompareSeries['points']) => {
  const seen = new Set<number>()
  return pts
    .map((p) => ({ time: Math.floor(new Date(p.time).getTime() / 1000) as UTCTimestamp, value: p.equity_cents / 100 }))
    .sort((a, b) => a.time - b.time)
    .filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
}

/** Legend swatch in the series colour. */
function Swatch({ slot }: { slot: number }) {
  if (slot < 0) return <span aria-hidden className="border-chart-neutral w-5 shrink-0 border-t-2 border-dashed" />
  return <span aria-hidden className={`${twClass[slot]} h-0.5 w-5 shrink-0 rounded-full`} />
}

/** Several equity curves on one price scale, with a starting-capital baseline. */
export function CompareChart({ series, baselineCents, height = 320 }: { series: CompareSeries[]; baselineCents?: number; height?: number }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme()
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const c = chartColors()
    const chart = createChart(el.current, chartOptions(height))
    const slot = slots(series)
    series.forEach((s, i) => {
      const line = chart.addSeries(LineSeries, {
        color: slot[i] < 0 ? c.neutral : c[order[slot[i]]], lineStyle: slot[i] < 0 ? LineStyle.Dashed : LineStyle.Solid, lineWidth: 2, title: s.label,
        priceLineVisible: false, lastValueVisible: true, priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
      })
      line.setData(toData(s.points))
      if (i === 0 && baselineCents !== undefined) {
        line.createPriceLine({ price: baselineCents / 100, color: g.muted, lineWidth: 1, lineStyle: LineStyle.Dotted, axisLabelVisible: false, title: '' })
      }
    })
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [series, baselineCents, height, theme])
  const legend = slots(series)
  return (
    <div className="space-y-3">
      <ul className="flex flex-wrap gap-x-5 gap-y-1 text-xs" aria-label="Legend">
        {series.map((s, i) => {
          const last = s.points.at(-1)?.equity_cents
          return (
            <li key={s.key} className="flex items-center gap-2">
              <Swatch slot={legend[i]} />
              <span className="font-medium">{s.label}</span>
              {last !== undefined && <span className="text-muted-foreground tabular-nums">{usd(last)}</span>}
            </li>
          )
        })}
        {baselineCents !== undefined && (
          <li className="text-muted-foreground flex items-center gap-2">
            <svg width="28" height="8" aria-hidden><line x1="1" y1="4" x2="27" y2="4" stroke="currentColor" strokeWidth="1" strokeDasharray="1 3" /></svg>
            Starting capital
          </li>
        )}
      </ul>
      <div ref={el} style={{ height }} className="w-full" data-testid="compare-chart" />
    </div>
  )
}

/** Horizontal P&L bars. Mixed signs diverge from a centre zero line;
 * otherwise bars grow from the left. Gains use chart-up, losses chart-down
 * (always signed, so meaning never relies on colour alone). */
export function PnlBars({ items }: { items: { key: string; label: string; cents: number; note?: string }[] }) {
  const maxAbs = Math.max(1, ...items.map((i) => Math.abs(i.cents)))
  const mixed = items.some((i) => i.cents < 0) && items.some((i) => i.cents > 0)
  const span = mixed ? 50 : 100
  return (
    <div className="space-y-4" data-testid="pnl-bars">
      {items.map((it) => {
        const w = Math.max((Math.abs(it.cents) / maxAbs) * span, it.cents === 0 ? 0 : 1)
        const neg = it.cents < 0
        const origin = mixed ? '50%' : '0'
        const pos = neg && mixed ? { right: '50%', width: `${w}%` } : { left: origin, width: `${w}%` }
        return (
          <div key={it.key} className="space-y-1.5" title={`${it.label}: ${usd(it.cents, true)}`}>
            <div className="flex items-baseline justify-between gap-3 text-sm">
              <span className="truncate font-medium">{it.label}</span>
              <span className={cn('tabular-nums', tone(it.cents))}>{usd(it.cents, true)}</span>
            </div>
            <div className="bg-muted/60 relative h-2.5 rounded-sm">
              {mixed && <div className="bg-muted-foreground/50 absolute -inset-y-0.5 left-1/2 w-px" aria-hidden />}
              {it.cents !== 0 && (
                <div className={neg ? 'bg-chart-down absolute inset-y-0 rounded-sm' : 'bg-chart-up absolute inset-y-0 rounded-sm'} style={pos} />
              )}
            </div>
            {it.note && <div className="text-muted-foreground text-xs tabular-nums">{it.note}</div>}
          </div>
        )
      })}
    </div>
  )
}
