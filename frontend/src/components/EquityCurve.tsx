import { AreaSeries, createChart, LineSeries, LineStyle, type UTCTimestamp } from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { alpha, chartColors, chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'

export interface EquityPoint {
  time: string
  cents: number
}

/** Grayscale equity area chart. An optional baseline (e.g. starting capital)
 * is drawn as a dotted price line. */
const toData = (points: EquityPoint[]) => {
  // The chart needs strictly increasing times: one point per second at most.
  const seen = new Set<number>()
  return points
    .map((p) => ({ time: Math.floor(new Date(p.time).getTime() / 1000) as UTCTimestamp, value: p.cents / 100 }))
    .sort((a, b) => a.time - b.time)
    .filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
}

/** compare, if given, is drawn as a thin dashed line (e.g. buy and hold). */
export function EquityCurve({ points, height = 220, baselineCents, compare }: {
  points: EquityPoint[]; height?: number; baselineCents?: number; compare?: EquityPoint[]
}) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme() // redraw in the new colors when the theme changes
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const c = chartColors()
    const chart = createChart(el.current, chartOptions(height))
    const series = chart.addSeries(AreaSeries, {
      lineColor: c.c1, topColor: alpha(c.c1, 0.35), bottomColor: alpha(c.c1, 0.02), lineWidth: 2,
      priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
    })
    series.setData(toData(points))
    if (compare && compare.length > 1) {
      const cmp = chart.addSeries(LineSeries, { color: c.c2, lineWidth: 2, lineStyle: LineStyle.Dashed, priceLineVisible: false,
        lastValueVisible: false, crosshairMarkerVisible: false, priceFormat: { type: 'price', precision: 2, minMove: 0.01 } })
      cmp.setData(toData(compare))
    }
    if (baselineCents !== undefined) {
      series.createPriceLine({ price: baselineCents / 100, color: g.muted, lineWidth: 1, lineStyle: LineStyle.Dotted,
        axisLabelVisible: false, title: '' })
    }
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [points, height, baselineCents, compare, theme])
  return <div ref={el} style={{ height }} className="w-full" data-testid="equity-chart" />
}
