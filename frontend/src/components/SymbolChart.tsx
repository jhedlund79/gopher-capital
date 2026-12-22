import {
  CandlestickSeries,
  createChart,
  createSeriesMarkers,
  HistogramSeries,
  type SeriesMarker,
  type UTCTimestamp,
} from 'lightweight-charts'
import { useEffect, useMemo, useRef, useState } from 'react'

import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { InlineError } from '@/components/LoadState'
import { shares } from '@/lib/format'
import { alpha, chartColors, chartOptions, fitSoon, grays } from '@/lib/chartTheme'
import { useResolvedTheme } from '@/lib/theme'
import { getBars, getSymbolSignals, getTrades } from '@/services/api'
import type { Bar, Fill, Signal } from '@/types/api'

const BAR_SECONDS = 300
const ts = (iso: string) => Math.floor(new Date(iso).getTime() / 1000)
const barTime = (iso: string) => (Math.floor(ts(iso) / BAR_SECONDS) * BAR_SECONDS) as UTCTimestamp

function Chart({ bars, signals, fills }: { bars: Bar[]; signals: Signal[]; fills: Fill[] }) {
  const el = useRef<HTMLDivElement>(null)
  const theme = useResolvedTheme() // redraw in the new colors when the theme changes
  useEffect(() => {
    if (!el.current) return
    const g = grays()
    const c = chartColors()
    const chart = createChart(el.current, chartOptions(360))
    const candles = chart.addSeries(CandlestickSeries, {
      upColor: c.up, downColor: c.down, borderUpColor: c.up, borderDownColor: c.down, wickUpColor: c.up, wickDownColor: c.down,
    })
    candles.priceScale().applyOptions({ scaleMargins: { top: 0.08, bottom: 0.25 } })
    candles.setData(bars.map((b) => ({ time: ts(b.start) as UTCTimestamp, open: b.open, high: b.high, low: b.low, close: b.close })))
    const volume = chart.addSeries(HistogramSeries, { color: g.grid, priceFormat: { type: 'volume' }, priceScaleId: 'vol', lastValueVisible: false, priceLineVisible: false })
    chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.8, bottom: 0 } })
    volume.setData(bars.map((b) => ({ time: ts(b.start) as UTCTimestamp, value: b.volume, color: alpha(b.close >= b.open ? c.up : c.down, 0.3) })))

    const first = bars.length ? ts(bars[0].start) : 0
    const markers: SeriesMarker<UTCTimestamp>[] = [
      ...signals
        .filter((s) => ts(s.bar_start) >= first)
        .map((s): SeriesMarker<UTCTimestamp> => ({
          time: barTime(s.bar_start), position: s.action === 'ENTER_LONG' ? 'belowBar' : 'aboveBar', color: c.c1,
          shape: s.action === 'ENTER_LONG' ? 'arrowUp' : 'arrowDown', text: s.action === 'ENTER_LONG' ? 'signal' : 'exit sig',
        })),
      ...fills
        .filter((f) => ts(f.filled_at) >= first)
        .map((f): SeriesMarker<UTCTimestamp> => ({
          time: barTime(f.filled_at), position: f.side === 'buy' ? 'belowBar' : 'aboveBar', color: f.side === 'buy' ? c.up : c.down,
          shape: f.side === 'buy' ? 'arrowUp' : 'arrowDown', text: `${f.side.toUpperCase()} ${shares(f.qty)} @ ${(f.price_cents / 100).toFixed(2)}`,
        })),
    ].sort((a, b) => a.time - b.time)
    createSeriesMarkers(candles, markers)
    chart.timeScale().fitContent()
    fitSoon(chart)
    return () => chart.remove()
  }, [bars, signals, fills, theme])
  return <div ref={el} className="h-[360px] w-full" data-testid="symbol-chart" />
}

export function SymbolChart({ symbols, initial, pollMs = 30_000 }: { symbols: string[]; initial?: string; pollMs?: number }) {
  const [symbol, setSymbol] = useState(initial && symbols.includes(initial) ? initial : (symbols[0] ?? 'SPY'))
  const loadBars = useMemo(() => (s: AbortSignal) => getBars(symbol, s), [symbol])
  const loadSignals = useMemo(() => (s: AbortSignal) => getSymbolSignals(symbol, s), [symbol])
  const loadFills = useMemo(() => (s: AbortSignal) => getTrades(s, 500), [])
  const bars = usePolling(loadBars, pollMs)
  const signals = usePolling(loadSignals, pollMs)
  const fills = usePolling(loadFills, pollMs)
  const symFills = fills.kind === 'ready' ? fills.data.fills.filter((f) => f.symbol === symbol) : []
  return (
    <Card>
      <CardHeader>
        <CardTitle>Price</CardTitle>
        <CardDescription>5-minute bars for the current or last session, with strategy signals and simulated fills.</CardDescription>
        <CardAction>
          <Select value={symbol} onValueChange={setSymbol}>
            <SelectTrigger className="w-28 font-mono" aria-label="Symbol">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {symbols.map((s) => (
                <SelectItem key={s} value={s} className="font-mono">
                  {s}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CardAction>
      </CardHeader>
      <CardContent>
        {bars.kind === 'loading' && <Skeleton className="h-[360px] w-full" />}
        {bars.kind === 'error' &&
          (/HTTP 404/.test(bars.message) ? (
            <EmptyChart symbol={symbol} />
          ) : (
            <InlineError what={`bars for ${symbol}`} message={bars.message} />
          ))}
        {bars.kind === 'ready' &&
          (bars.data.bars.length === 0 ? (
            <EmptyChart symbol={symbol} />
          ) : (
            <Chart bars={bars.data.bars} signals={signals.kind === 'ready' ? signals.data.signals : []} fills={symFills} />
          ))}
      </CardContent>
    </Card>
  )
}

/** No bars stored yet (fresh install, or the calendar has not been synced). */
function EmptyChart({ symbol }: { symbol: string }) {
  return (
    <div className="text-muted-foreground flex h-[200px] flex-col items-center justify-center gap-1 rounded-md border border-dashed text-center text-sm">
      <p className="text-foreground font-medium">No price data for {symbol} yet</p>
      <p className="max-w-md text-xs">
        Bars appear after the first market-data sync. Turn on MARKET_SYNC_ENABLED, or sync now from the setup checklist (command palette → “Open setup
        checklist”).
      </p>
    </div>
  )
}
