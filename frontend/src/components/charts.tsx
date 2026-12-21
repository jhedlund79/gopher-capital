import {
  AreaSeries,
  CandlestickSeries,
  createChart,
  createSeriesMarkers,
  HistogramSeries,
  LineSeries,
  LineStyle,
  type UTCTimestamp,
} from 'lightweight-charts'
import { useEffect, useRef } from 'react'

import { alpha, chartColors, chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'
import type { Bar, EquityPt, Fill, PerfDay } from '@/types/api'

const sec = (iso: string) => Math.floor(new Date(iso).getTime() / 1000) as UTCTimestamp

function uniq<T extends { time: UTCTimestamp }>(pts: T[]): T[] {
  const seen = new Set<number>()
  return pts.sort((a, b) => a.time - b.time).filter((p) => (seen.has(p.time) ? false : (seen.add(p.time), true)))
}

/** Drawdown from the running peak (≤ 0), as a filled area. */
export function DrawdownChart({ points, height = 140 }: { points: EquityPt[]; height?: number }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme()
  useEffect(() => {
    if (!el.current) return
    const c = chartColors()
    const chart = createChart(el.current, chartOptions(height))
    const s = chart.addSeries(AreaSeries, {
      lineColor: c.down, topColor: alpha(c.down, 0.04), bottomColor: alpha(c.down, 0.35), lineWidth: 2, invertFilledArea: true,
      priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
    })
    s.setData(uniq(points.map((p) => ({ time: sec(p.time), value: p.equity_cents / 100 }))))
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [points, height, theme])
  return <div ref={el} style={{ height }} className="w-full" data-testid="drawdown-chart" />
}

/** Daily P&L bars (chart-up for gains, chart-down for losses) plus a cumulative line. */
export function DailyPnlChart({ days, height = 220 }: { days: PerfDay[]; height?: number }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme()
  useEffect(() => {
    if (!el.current) return
    const c = chartColors()
    const chart = createChart(el.current, { ...chartOptions(height), timeScale: { ...chartOptions(height).timeScale, timeVisible: false } })
    const bars = chart.addSeries(HistogramSeries, { priceFormat: { type: 'price', precision: 2, minMove: 0.01 }, priceLineVisible: false })
    const cum = chart.addSeries(LineSeries, { color: c.c3, lineWidth: 2, lineStyle: LineStyle.Dashed, priceLineVisible: false,
      lastValueVisible: false, priceScaleId: 'cum' })
    chart.priceScale('cum').applyOptions({ visible: false })
    let run = 0
    const t = (d: string) => (Date.parse(`${d}T16:00:00Z`) / 1000) as UTCTimestamp
    bars.setData(days.map((d) => ({ time: t(d.date), value: d.pnl_cents / 100, color: d.pnl_cents >= 0 ? c.up : c.down })))
    cum.setData(days.map((d) => ((run += d.pnl_cents), { time: t(d.date), value: run / 100 })))
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [days, height, theme])
  return <div ref={el} style={{ height }} className="w-full" data-testid="daily-chart" />
}

/** Horizontal bar list for breakdowns, signed: chart-up for gains, chart-down for losses. */
export function BarList({ rows, format }: { rows: { key: string; value: number; sub?: string }[]; format: (v: number) => string }) {
  const max = Math.max(1, ...rows.map((r) => Math.abs(r.value)))
  return (
    <div className="space-y-2">
      {rows.map((r) => (
        <div key={r.key} className="grid grid-cols-[6rem_1fr_6.5rem] items-center gap-3 text-sm">
          <span className="truncate font-mono text-xs font-medium">{r.key}</span>
          <div className="bg-muted relative h-2 overflow-hidden rounded-full">
            <div
              className={r.value >= 0 ? 'bg-chart-up h-full rounded-full' : 'bg-chart-down h-full rounded-full'}
              style={{ width: `${(Math.abs(r.value) / max) * 100}%` }}
            />
          </div>
          <span className={`text-right tabular-nums ${r.value < 0 ? 'font-semibold' : ''}`}>
            {format(r.value)}
            {r.sub && <span className="text-muted-foreground block text-[11px] font-normal">{r.sub}</span>}
          </span>
        </div>
      ))}
    </div>
  )
}

/** Candles around one trade with entry/exit markers and stop/target lines. */
export function TradeChart({ bars, fills, stop, target, entry, height = 320 }: {
  bars: Bar[]
  fills: Fill[]
  stop?: number
  target?: number
  entry?: number
  height?: number
}) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme()
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const c = chartColors()
    const chart = createChart(el.current, chartOptions(height))
    {
      const candles = chart.addSeries(CandlestickSeries, {
        upColor: c.up, downColor: c.down, borderUpColor: c.up, borderDownColor: c.down, wickUpColor: c.up, wickDownColor: c.down,
      })
      candles.setData(uniq(bars.map((b) => ({ time: sec(b.start), open: b.open, high: b.high, low: b.low, close: b.close }))))
      const line = (price: number | undefined, title: string, color: string, style: LineStyle) =>
        price && candles.createPriceLine({ price, color, lineWidth: 1, lineStyle: style, axisLabelVisible: true, title })
      line(stop, 'stop', c.down, LineStyle.Dashed)
      line(target, 'target', c.up, LineStyle.Dashed)
      line(entry, 'entry', g.muted, LineStyle.Dotted)
      const barSec = 300
      createSeriesMarkers(candles, fills
        .map((f) => ({
          time: (Math.floor(sec(f.filled_at) / barSec) * barSec) as UTCTimestamp,
          position: f.side === 'buy' ? ('belowBar' as const) : ('aboveBar' as const),
          color: f.side === 'buy' ? c.up : c.down,
          shape: f.side === 'buy' ? ('arrowUp' as const) : ('arrowDown' as const),
          text: `${f.side === 'buy' ? 'BUY' : 'SELL'} ${f.qty} @ ${(f.price_cents / 100).toFixed(2)}`,
        }))
        .sort((a, b) => a.time - b.time))
      chart.timeScale().fitContent()
      fitSoon(chart)
    }
    return () => chart.remove()
  }, [bars, fills, stop, target, entry, height, theme])
  return <div ref={el} style={{ height }} className="w-full" data-testid="trade-chart" />
}
