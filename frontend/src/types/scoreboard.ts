export type ScoreVerdict = 'ahead' | 'behind' | 'unclear' | 'flattered' | 'same' | 'early' | 'unknown'

/** One strategy next to the S&P 500. Returns are fractions, a year each when
 * per_year is set; lead, luck_low and luck_high are differences from benchmark. */
export interface ScoreRow {
  id: string
  name: string
  kind: 'trading' | 'daily' | 'portfolio' | 'longterm'
  status: string
  from: string
  to: string
  ends?: string
  returns: number
  per_year: boolean
  return: number
  before_data?: number
  benchmark?: number
  lead?: number
  luck_low?: number
  luck_high?: number
  luck?: number
  luck_before_data?: boolean
  verdict: ScoreVerdict
  note?: string
}

export interface ScoreSection {
  headline: string
  rows: ScoreRow[]
  left_out?: number
}

export interface Scoreboard {
  generated_at: string
  benchmark: string
  min_returns: number
  runs: ScoreSection
  tests: ScoreSection
}
