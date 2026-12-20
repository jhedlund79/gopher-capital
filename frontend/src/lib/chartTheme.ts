import { ColorType, TickMarkType, type ChartOptions, type DeepPartial, type Time } from 'lightweight-charts'

/** Grayscale palette for charts (D-019), following the selected light/dark theme. */
export function grays() {
  const dark = typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
  return dark
    ? { bg: '#0a0a0a', text: '#a3a3a3', grid: '#262626', line: '#fafafa', up: '#d4d4d4', down: '#525252', muted: '#737373' }
    : { bg: '#ffffff', text: '#737373', grid: '#f5f5f5', line: '#171717', up: '#a3a3a3', down: '#171717', muted: '#a3a3a3' }
}

const etTick = {
  time: new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hour: 'numeric', minute: '2-digit' }),
  day: new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', month: 'short', day: 'numeric' }),
}

/** Axis labels in exchange time (New York), not UTC. */
function tickMark(t: Time, type: TickMarkType): string {
  const d = new Date((t as number) * 1000)
  return type === TickMarkType.Time || type === TickMarkType.TimeWithSeconds ? etTick.time.format(d) : etTick.day.format(d)
}

const etTime = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })

export function chartOptions(height: number): DeepPartial<ChartOptions> {
  const g = grays()
  return {
    height,
    autoSize: true,
    layout: { background: { type: ColorType.Solid, color: 'transparent' }, textColor: g.text, attributionLogo: false },
    grid: { vertLines: { color: g.grid }, horzLines: { color: g.grid } },
    rightPriceScale: { borderColor: g.grid },
    timeScale: { borderColor: g.grid, timeVisible: true, secondsVisible: false, tickMarkFormatter: tickMark },
    localization: { timeFormatter: (t: number) => etTime.format(new Date(t * 1000)) },
    crosshair: { vertLine: { color: g.muted }, horzLine: { color: g.muted } },
  }
}

/** Fit the content once the auto-sized chart has its real width. */
export function fitSoon(chart: { timeScale(): { fitContent(): void } }) {
  requestAnimationFrame(() => chart.timeScale().fitContent())
}
