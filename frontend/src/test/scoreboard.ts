import type { ScoreRow, Scoreboard } from '@/types/scoreboard'

const run = (r: Partial<ScoreRow> & Pick<ScoreRow, 'id' | 'name' | 'kind' | 'return' | 'verdict'>): ScoreRow => ({
  status: 'running', from: '2026-12-22', to: '2027-01-15', ends: '2027-01-21', returns: 17, per_year: false, benchmark: 0.012, lead: r.return - 0.012, ...r,
})
const test = (r: Partial<ScoreRow> & Pick<ScoreRow, 'id' | 'name' | 'kind' | 'return' | 'verdict'>): ScoreRow =>
  run({ status: 'test', from: '2017-01-04', to: '2026-12-18', ends: undefined, returns: 501, per_year: true, benchmark: 0.142, lead: r.return - 0.142, ...r })

/** Illustrative numbers, not real results. */
export const scoreboard: Scoreboard = {
  generated_at: '2027-01-16T00:00:00Z', benchmark: 'SPY', min_returns: 15,
  runs: {
    headline: '1 of 2 is ahead of the S&P 500, but not by more than luck explains. 30-day run did worse than bad luck explains.', left_out: 1,
    rows: [
      run({ id: 'sim_1', name: '30-day run', kind: 'trading', return: -0.087, before_data: -0.006, luck_low: -0.031, luck_high: 0.032, luck: 0.004, verdict: 'behind' }),
      run({ id: 'portfolio-1', name: 'S&P 500', kind: 'portfolio', return: 0.012, lead: 0, verdict: 'same' }),
      run({ id: 'portfolio-2', name: 'ARKK', kind: 'portfolio', return: 0.041, luck_low: -0.061, luck_high: 0.065, luck: 0.21, verdict: 'unclear' }),
      run({ id: 'daily', name: 'Strongest funds', kind: 'daily', from: '2027-01-11', ends: undefined, returns: 5, return: 0.004, benchmark: 0.006, lead: -0.002, verdict: 'early' }),
    ],
  },
  tests: {
    headline: 'Only a test that is known to look too good is ahead of the S&P 500. Current trading strategy and Buy short dips did worse than bad luck explains.',
    rows: [
      test({ id: 'test-trading', name: 'Current trading strategy', kind: 'trading', from: '2026-01-05', per_year: false, returns: 49, return: -1.381, before_data: -0.249, benchmark: 0.079, lead: -1.46, luck_low: -0.13, luck_high: 0.148, luck: 0.0004, luck_before_data: true, verdict: 'behind' }),
      test({ id: 'test-rotation', name: 'Strongest funds', kind: 'daily', return: 0.082, luck_low: -0.066, luck_high: 0.07, luck: 0.08, verdict: 'unclear' }),
      test({ id: 'test-trend', name: 'S&P 500 with a trend filter', kind: 'daily', return: 0.09, luck_low: -0.061, luck_high: 0.065, luck: 0.09, verdict: 'unclear' }),
      test({ id: 'test-dip', name: 'Buy short dips', kind: 'daily', return: 0.012, luck_low: -0.082, luck_high: 0.088, luck: 0.007, verdict: 'behind' }),
      test({ id: 'test-longterm', name: 'Long-term picks', kind: 'longterm', from: '2021-12-22', returns: 1250, return: 0.263, benchmark: 0.135, lead: 0.128, luck_low: -0.1, luck_high: 0.11, luck: 0.03, verdict: 'flattered', note: "Looks better than it was: it picks from today's large companies, which are the ones that did well." }),
    ],
  },
}
