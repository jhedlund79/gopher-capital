import { AreaSeries, createChart, LineStyle, type UTCTimestamp } from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'

export interface EquityPoint {
  time: string
  cents: number
}

/** Grayscale equity area chart. An optional baseline (e.g. starting capital)
 * is drawn as a dashed price line. */
export function EquityCurve({ points, height = 220, baselineCents }: { points: EquityPoint[]; height?: number; baselineCents?: number }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme() // redraw in the new colors when the theme changes
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const chart = createChart(el.current, chartOptions(height))
    const series = chart.addSeries(AreaSeries, {
      lineColor: g.line, topColor: `${g.line}33`, bottomColor: `${g.line}00`, lineWidth: 2,
      priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
    })
    // The chart needs strictly increasing times: one point per second at most.
    const seen = new Set<number>()
    const data = points
      .map((p) => ({ time: Math.floor(new Date(p.time).getTime() / 1000) as UTCTimestamp, value: p.cents / 100 }))
      .sort((a, b) => a.time - b.time)
      .filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
    series.setData(data)
    if (baselineCents !== undefined) {
      series.createPriceLine({ price: baselineCents / 100, color: g.muted, lineWidth: 1, lineStyle: LineStyle.Dashed,
        axisLabelVisible: false, title: '' })
    }
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [points, height, baselineCents, theme])
  return <div ref={el} style={{ height }} className="w-full" data-testid="equity-chart" />
}
