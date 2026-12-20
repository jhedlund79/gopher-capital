/** Display names for strategy IDs (kept short for tables and badges). */
const SHORT: Record<string, string> = {
  momentum: 'Momentum',
  orb: 'ORB',
  unattributed: 'Unattributed',
}

const LONG: Record<string, string> = {
  momentum: 'Intraday momentum',
  orb: 'Opening-range breakout',
  unattributed: 'Unattributed',
}

/** Short label: "orb" → "ORB"; unknown IDs are shown as given; "" → "—". */
export function strategyLabel(id: string | undefined): string {
  if (!id) return '—'
  return id
    .split('+')
    .map((p) => SHORT[p] ?? p)
    .join(' + ')
}

/** Full name: "orb" → "Opening-range breakout". */
export function strategyName(id: string | undefined): string {
  if (!id) return 'Unknown strategy'
  return id
    .split('+')
    .map((p) => LONG[p] ?? p)
    .join(' + ')
}

/** One strategy's results row (performance group or final-report entry). */
export interface StrategyRow {
  strategy: string
  trades: number
  wins: number
  win_rate: number
  net_pnl_cents: number
  /** Optional signal counts (final report). */
  entry_signals?: number
  executed?: number
}

/** Rows from performance groups (key = strategy ID). */
export const rowsFromGroups = (gs: { key: string; trades: number; wins: number; win_rate: number; net_pnl_cents: number }[] | undefined): StrategyRow[] =>
  (gs ?? []).map((g) => ({ strategy: g.key, trades: g.trades, wins: g.wins, win_rate: g.win_rate, net_pnl_cents: g.net_pnl_cents }))
