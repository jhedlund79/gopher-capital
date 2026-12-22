import { ColorType, TickMarkType, type ChartOptions, type DeepPartial, type Time } from 'lightweight-charts'

let probe: CanvasRenderingContext2D | null | undefined

/** Resolves a CSS colour variable (e.g. oklch) to rgb() for the chart library. */
function cssColor(name: string, fallback: string): string {
  if (typeof document === 'undefined') return fallback
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  if (!v) return fallback
  probe ??= document.createElement('canvas').getContext('2d', { willReadFrequently: true })
  if (!probe) return fallback
  probe.clearRect(0, 0, 1, 1)
  probe.fillStyle = fallback
  probe.fillStyle = v
  probe.fillRect(0, 0, 1, 1)
  const [r, g, b] = probe.getImageData(0, 0, 1, 1).data
  return `rgb(${r}, ${g}, ${b})`
}

/** Chart colours for the current theme (D-074): c1..c5 are series, neutral is a
 * benchmark, up/down are gains and losses. */
export function chartColors() {
  return {
    c1: cssColor('--chart-1', '#2a78d6'),
    c2: cssColor('--chart-2', '#eda100'),
    c3: cssColor('--chart-3', '#4a3aa7'),
    c4: cssColor('--chart-4', '#1baf7a'),
    c5: cssColor('--chart-5', '#c2417c'),
    neutral: cssColor('--chart-neutral', '#808080'),
    up: cssColor('--chart-up', '#00845a'),
    down: cssColor('--chart-down', '#c93a45'),
  }
}

/** With alpha (0..1), for area fills and volume bars. */
export const alpha = (rgb: string, a: number) => rgb.replace('rgb(', 'rgba(').replace(')', `, ${a})`)

/** Grayscale chrome for charts (axes, grid, text), following the selected light/dark theme. */
export function grays() {
  const dark = typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
  return dark
    ? { bg: '#0a0a0a', text: '#a3a3a3', grid: '#262626', line: '#fafafa', up: '#d4d4d4', down: '#525252', muted: '#737373' }
    : { bg: '#ffffff', text: '#737373', grid: '#f5f5f5', line: '#171717', up: '#a3a3a3', down: '#171717', muted: '#a3a3a3' }
}

const etTick = {
  time: new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hour: 'numeric', minute: '2-digit' }),
  year: new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', year: 'numeric' }),
  day: new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', month: 'short', day: 'numeric' }),
}

/** Axis labels in exchange time (New York), not UTC. */
function tickMark(t: Time, type: TickMarkType): string {
  const d = new Date((t as number) * 1000)
  if (type === TickMarkType.Year) return etTick.year.format(d)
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
