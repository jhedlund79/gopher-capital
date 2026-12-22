const exchangeFmt = new Intl.DateTimeFormat('en-US', {
  timeZone: 'America/New_York',
  weekday: 'short',
  month: 'short',
  day: 'numeric',
  hour: 'numeric',
  minute: '2-digit',
  timeZoneName: 'short',
})

/** Formats an ISO timestamp in exchange time (New York). */
export function exchangeTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '—' : exchangeFmt.format(d)
}

/** "3m ago" style relative time. */
export function ago(iso: string | undefined, now = Date.now()): string {
  if (!iso) return 'never'
  const s = Math.round((now - new Date(iso).getTime()) / 1000)
  if (s < 5) return 'just now'
  if (s < 60) return `${s}s ago`
  if (s < 3600) return `${Math.round(s / 60)}m ago`
  if (s < 86400) return `${Math.round(s / 3600)}h ago`
  return `${Math.round(s / 86400)}d ago`
}

/** Formats integer cents as dollars: 123456 → "$1,234.56". */
export function usd(cents: number | undefined, signed = false): string {
  if (cents === undefined) return '—'
  const s = (Math.abs(cents) / 100).toLocaleString('en-US', { style: 'currency', currency: 'USD' })
  if (cents < 0) return `−${s}`
  return signed && cents > 0 ? `+${s}` : s
}

const shortFmt = new Intl.DateTimeFormat('en-US', {
  timeZone: 'America/New_York', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit',
})

/** Short exchange-time timestamp: "Dec 21, 10:35 AM". */
export const etShort = (iso: string) => shortFmt.format(new Date(iso))

/** "end_of_day" → "End of day". */
export function human(s: string): string {
  const t = s.replace(/[_-]/g, ' ').replace(/\b(ema|rsi|atr|vwap|ai|roc|eod|pnl|csv)\b/gi, (w) => w.toUpperCase())
  return t.charAt(0).toUpperCase() + t.slice(1)
}

const sharesFmt = new Intl.NumberFormat('en-US', { maximumFractionDigits: 4 })

/** Share quantity: whole numbers as is, fractions to at most 4 decimals. */
export function shares(q: number): string {
  return sharesFmt.format(q)
}

const dayFmt = new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', weekday: 'short', month: 'short', day: 'numeric' })

/** A session date (YYYY-MM-DD) as "Fri, Dec 18". */
export const sessionDay = (d: string) => (/^\d{4}-\d{2}-\d{2}$/.test(d) ? dayFmt.format(new Date(`${d}T12:00:00Z`)) : d)

/** A fraction as a signed percent: 0.123 → "+12.3%". */
export const signedPct = (x: number, digits = 1) => {
  const t = Math.abs(x * 100).toFixed(digits)
  return `${Number(t) === 0 ? '' : x > 0 ? '+' : '−'}${t}%`
}

const longDayFmt = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' })

/** A date (YYYY-MM-DD) as "Dec 18, 2026". */
export const longDay = (d: string) => (/^\d{4}-\d{2}-\d{2}$/.test(d) ? longDayFmt.format(new Date(`${d}T12:00:00Z`)) : d)

/** A typed number ("1,234.5" or "$12") or NaN; empty is the fallback. "12,5" is refused, not read as 125. */
export const num = (s: string, empty = NaN) => {
  const t = s.replace(/[$\s]/g, '')
  if (t.includes(',') && !/^-?\d{1,3}(,\d{3})+(\.\d*)?$/.test(t)) return NaN
  return t === '' ? empty : Number(t.replaceAll(',', ''))
}

/** Text colour for a signed amount: green above zero, red below, plain at zero. */
export const tone = (n: number | null | undefined) => (!n ? '' : n > 0 ? 'text-positive' : 'text-negative')
