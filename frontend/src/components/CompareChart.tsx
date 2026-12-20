import { createChart, LineSeries, LineStyle, type UTCTimestamp } from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'
import { usd } from '@/lib/format'

export interface CompareSeries {
  key: string
  label: string
  points: { time: string; equity_cents: number }[]
}

/** Monochrome series styles (D-019): identity comes from line style and
 * weight plus the legend, never from color alone. Fixed order, never cycled. */
const tones = ['line', 'line', 'line', 'muted', 'muted'] as const
const dashes = ['', '6 4', '2 3', '10 5', '1 5']
const lineStyles = () => [LineStyle.Solid, LineStyle.Dashed, LineStyle.Dotted, LineStyle.LargeDashed, LineStyle.SparseDotted]

const toData = (pts: CompareSeries['points']) => {
  const seen = new Set<number>()
  return pts
    .map((p) => ({ time: Math.floor(new Date(p.time).getTime() / 1000) as UTCTimestamp, value: p.equity_cents / 100 }))
    .sort((a, b) => a.time - b.time)
    .filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
}

/** Legend swatch drawn with the same dash pattern as the line. */
function Swatch({ i }: { i: number }) {
  const dash = dashes[i % dashes.length]
  return (
    <svg width="28" height="8" aria-hidden className={tones[i % tones.length] === 'muted' ? 'text-muted-foreground' : 'text-foreground'}>
      <line x1="1" y1="4" x2="27" y2="4" stroke="currentColor" strokeWidth="2" strokeDasharray={dash} strokeLinecap="round" />
    </svg>
  )
}

/** Several equity curves on one price scale, with a starting-capital baseline. */
export function CompareChart({ series, baselineCents, height = 320 }: { series: CompareSeries[]; baselineCents?: number; height?: number }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme()
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const chart = createChart(el.current, chartOptions(height))
    const ls = lineStyles()
    series.forEach((s, i) => {
      const line = chart.addSeries(LineSeries, {
        color: tones[i % tones.length] === 'muted' ? g.muted : g.line, lineWidth: 2, lineStyle: ls[i % ls.length], title: s.label,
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
  return (
    <div className="space-y-3">
      <ul className="flex flex-wrap gap-x-5 gap-y-1 text-xs" aria-label="Legend">
        {series.map((s, i) => {
          const last = s.points.at(-1)?.equity_cents
          return (
            <li key={s.key} className="flex items-center gap-2">
              <Swatch i={i} />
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
 * otherwise bars grow from the left. Monochrome: gains solid, losses
 * hatched and labeled in bold, so sign never relies on shade. */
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
              <span className={neg ? 'font-semibold tabular-nums' : 'tabular-nums'}>{usd(it.cents, true)}</span>
            </div>
            <div className="bg-muted/60 relative h-2.5 rounded-sm">
              {mixed && <div className="bg-muted-foreground/50 absolute -inset-y-0.5 left-1/2 w-px" aria-hidden />}
              {it.cents !== 0 && (
                <div className={neg
                  ? 'border-foreground text-foreground absolute inset-y-0 rounded-sm border bg-[repeating-linear-gradient(135deg,currentColor_0_1px,transparent_1px_4px)]'
                  : 'bg-foreground absolute inset-y-0 rounded-sm'} style={pos} />
              )}
            </div>
            {it.note && <div className="text-muted-foreground text-xs tabular-nums">{it.note}</div>}
          </div>
        )
      })}
    </div>
  )
}
