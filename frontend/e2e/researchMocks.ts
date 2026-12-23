// Illustrative fixtures for the Daily strategy, Company stock and monthly
// report screens (not real data).
const days = (n: number, end = '2026-12-18') => {
  const out: string[] = []
  const d = new Date(`${end}T12:00:00Z`)
  while (out.length < n) {
    if (d.getUTCDay() % 6 !== 0) out.unshift(d.toISOString().slice(0, 10))
    d.setUTCDate(d.getUTCDate() - 1)
  }
  return out
}
const weeks = days(2500).filter((_, i) => i % 5 === 0)
const curve = (perYear: number, swing: number) =>
  weeks.map((date, i) => ({ date, value_cents: Math.round(100_000 * (1 + perYear) ** (i / 52) * (1 + Math.sin(i / 30) * swing)) }))

const rules = [
  { id: 'rotation', name: 'Strongest funds', description: 'Holds the 3 strongest of 10 broad funds (stocks, bonds, gold, commodities) and checks once a month.', symbols: ['SPY', 'QQQ', 'IWM', 'EFA', 'EEM', 'VNQ', 'TLT', 'IEF', 'GLD', 'DBC'], slots: 3 },
  { id: 'trend', name: 'S&P 500 with a trend filter', description: 'Holds SPY while it is above its 200-day average, and cash otherwise.', symbols: ['SPY'], slots: 1 },
  { id: 'dip', name: 'Buy short dips', description: 'Buys index funds after a sharp two-day drop inside an uptrend and sells on the bounce.', symbols: ['SPY', 'QQQ', 'IWM'], slots: 1 },
]
const stats = (cagr: number, dd: number, vol: number, sharpe: number) => ({ total_return: (1 + cagr) ** 9.95 - 1, cagr, max_drawdown: dd, volatility: vol, sharpe })
const result = (i: number, st: ReturnType<typeof stats>, over: object) => ({
  ...rules[i], stats: st, final_cents: Math.round(100_000 * (1 + st.total_return)), costs_cents: 11_490, trades: 119, wins: 46, in_market: 0.98,
  halves: [{ label: '2017-01-04 to 2021-12-22', rule: 0.54, benchmark: 1.253 }, { label: '2021-12-22 to 2026-12-18', rule: 0.423, benchmark: 0.663 }],
  years: [2022, 2023, 2024, 2025, 2026].map((y, k) => ({ label: String(y), rule: [-0.127, 0.143, 0.139, 0.218, 0.008][k], benchmark: [-0.182, 0.262, 0.249, 0.177, 0.079][k] })),
  verdict: 'worse', verdict_text: 'Did worse than holding SPY over the whole period.', curve: curve(st.cagr, 0.04), same_dates: 0.02, ...over,
})
const paperDays = days(30)
export const dailyView = {
  available: true, rules: [...rules, { id: 'hold', name: 'Hold the S&P 500', description: 'Buys SPY, the fund that holds the S&P 500, and keeps it.', symbols: ['SPY'], slots: 1 }], benchmark: 'SPY', status: { running: false },
  backtest: {
    from: '2017-01-04', to: '2026-12-18', ran_at: '2026-12-21T14:00:00Z', feed: 'sip', capital_cents: 100_000, cost_bps: 10,
    benchmark: 'SPY', benchmark_stats: stats(0.142, 0.338, 0.18, 0.83), benchmark_final_cents: 374_491, benchmark_curve: curve(0.142, 0.08),
    rules: [
      result(0, stats(0.082, 0.207, 0.136, 0.65), {}),
      result(1, stats(0.09, 0.204, 0.122, 0.77), { verdict: 'calmer', verdict_text: 'Earned less than SPY, with smaller drops.', trades: 27, wins: 12, in_market: 0.83 }),
      result(2, stats(0.012, 0.165, 0.06, 0.23), { trades: 242, wins: 159, in_market: 0.2 }),
    ],
    intraday: { run_id: 'bt_1', strategy_id: 'momentum', from: '2026-01-05', to: '2026-12-18', sessions: 242, trades: 507, capital_cents: 100_000, net_pnl_cents: -24_868, data_cost_cents: 113_188, return: -0.249, return_after_data: -1.381, benchmark: 0.079 },
    monthly_data_cents: 9_900,
    caveats: ['Every rule tested is shown, including the losing ones.', 'Past results do not predict future returns. This is research, not financial advice.'],
  },
  paper: {
    rule: 'rotation', active: true, started_at: '2026-11-09T12:00:00Z', capital_cents: 100_000, cash_cents: 1_204, last_date: '2026-12-18',
    positions: ['QQQ', 'GLD', 'EFA'].map((symbol, i) => ({ symbol, since: paperDays[0], cost_cents: 33_266, paid_cents: 33_300, value_cents: 33_300 + [1_450, -380, 610][i] })),
    pending: { signal_date: '2026-12-18', made_at: '2026-12-21T12:00:00Z', hold: ['QQQ', 'GLD', 'EEM'] },
    points: paperDays.map((date, i) => ({ date, value_cents: Math.round(99_900 + i * 70 + Math.sin(i) * 300), benchmark_cents: Math.round(99_900 + i * 95 + Math.cos(i) * 350), invested: true })),
    trades: [{ symbol: 'IWM', bought: '2026-11-10', sold: '2026-12-02', paid_cents: 33_300, got_cents: 32_890, pnl_cents: -410 }], costs_cents: 166, missed: 0,
  },
}

const lot = (id: number, date: string, shares: number, withheld: number, price: number, over: object = {}) => ({
  id, date, grant: 'RSU 2024 award', shares, withheld, withheld_known: true, price, source: 'import', upcoming: false, sold: 0, held: shares - withheld,
  income_cents: shares * price * 100, basis_cents: (shares - withheld) * price * 100, value_cents: (shares - withheld) * 31_000,
  gain_cents: (shares - withheld) * (31_000 - price * 100), long_term_on: '2026-02-03', long_term: true, days_to_long_term: 0, needs_price: false, sales: [], ...over,
})
export const rsuView = {
  settings: { symbol: 'AXP', other_savings_cents: 5_000_000 }, quote: { price: 310, date: '2026-12-18' }, today: '2026-12-21',
  lots: [
    { ...lot(5, '2027-02-01', 20, 0, 0), upcoming: true, held: 0, basis_cents: 0, value_cents: 0, gain_cents: null, long_term: false },
    lot(4, '2026-08-03', 10, 4, 0, { needs_price: true, gain_cents: null, basis_cents: 0, long_term: false, long_term_on: '2027-08-04', days_to_long_term: 226 }),
    lot(3, '2026-02-02', 20, 7, 320, { long_term: false, long_term_on: '2027-02-03', days_to_long_term: 44 }),
    lot(2, '2025-02-03', 20, 7, 250, { sold: 5, held: 8, basis_cents: 200_000, value_cents: 248_000, gain_cents: 48_000,
      sales: [{ id: 1, vest_id: 2, date: '2026-05-14', shares: 5, proceeds_cents: 148_000, source: 'manual', gain_cents: 23_000, long_term: true }] }),
  ],
  totals: { held: 27, value_cents: 837_000, basis_cents: 616_000, long_term_held: 8, long_term_gain_cents: 48_000, short_term_held: 19, short_term_gain_cents: -13_000,
    missing_price: 1, missing_withheld: 0, upcoming_shares: 20, upcoming_value_cents: 620_000, next_vest: '2027-02-01', share_of_savings: 0.1434 },
}

export const monthlyReports = { reports: [{ month: '2026-11', sent_at: '2026-12-01T15:00:00Z', phone: true, report: {
  month: '2026-11', complete: true, real_money: false, generated_at: '2026-12-01T15:00:00Z', title: 'November 2026 report',
  text: 'Trading run: -$12.40 (-1.2%), 41 trades, 13 won. SPY +1.9%.\nAfter $99.00 of market data: -$111.40.\nLong-term picks: +2.1%, now $1021.00. SPY +1.9%.',
} }] }

const invested = days(60)
const mixes = [
  { id: 'market', name: 'Whole market', horizon: 'long', rebalance: 'yearly', description: 'US stocks, foreign stocks and some bonds through three broad funds.', holdings: [{ symbol: 'VTI', weight_bps: 6000 }, { symbol: 'VXUS', weight_bps: 3000 }, { symbol: 'BND', weight_bps: 1000 }] },
  { id: 'growth', name: 'Fast growers', horizon: 'medium', rebalance: 'quarterly', description: 'Large growth companies, mostly technology.', holdings: ['NVDA', 'MSFT', 'AMZN', 'META'].map((symbol) => ({ symbol, weight_bps: 2500 })) },
]
const paper = (id: number, name: string, symbols: string[], gain: number, over: object = {}) => {
  const part = Math.round(960_000 / symbols.length)
  const positions = symbols.map((symbol, i) => ({ symbol, since: invested[0], paid_cents: part, value_cents: Math.round(part * (1 + gain + (i - 1) * 0.02)), price: 100 }))
  const value = positions.reduce((s, x) => s + x.value_cents, 40_000)
  return {
    id, name, created_at: '2026-09-28T15:00:00Z', capital_cents: 1_000_000, cash_cents: 40_000, positions, orders: [], targets: [], rebalance: 'none', last_date: '2026-12-18',
    points: invested.map((date, i) => ({ date, value_cents: Math.round(1_000_000 + ((value - 1_000_000) * i) / 59 + Math.sin(i / 3) * 6_000 * (1 - i / 59)), benchmark_cents: Math.round(999_000 + i * 700 + Math.cos(i / 4) * 5_000) })),
    trades: symbols.map((symbol) => ({ date: invested[0], symbol, side: 'buy', amount_cents: part, price: 100, fee_cents: 320, pnl_cents: 0, reason: 'start' })),
    costs_cents: 960, stats: { value_cents: value, return: value / 1_000_000 - 1, benchmark_return: 0.041, max_drawdown: 0.034, benchmark_max_drawdown: 0.028 }, ...over,
  }
}
export const portfoliosView = {
  available: true, market_open: true, benchmark: 'SPY', cost_bps: 10, mixes,
  portfolios: [
    paper(1, 'My picks', ['COST', 'KO', 'AMZN'], 0.062, { orders: [{ id: 9, symbol: 'JNJ', side: 'buy', amount_cents: 35_000, placed_at: '2026-12-21T15:00:00Z' }] }),
    paper(2, 'Whole market', ['VTI', 'VXUS', 'BND'], 0.031, { rebalance: 'yearly' }),
    paper(4, 'ARKK for 30 days', ['ARKK'], 0.012, { ends: '2027-01-21' }),
    paper(3, 'Fast growers', ['NVDA', 'MSFT', 'META'], -0.018, { rebalance: 'quarterly' }),
  ],
}
export const mixSimulation = {
  from: '2021-12-22', to: '2026-12-18', capital_cents: 1_000_000, final_cents: 1_512_300, benchmark_final_cents: 1_880_100,
  stats: stats(0.086, 0.251, 0.15, 0.6), benchmark_stats: stats(0.135, 0.245, 0.17, 0.8), costs_cents: 2_100,
  years: [2022, 2023, 2024, 2025, 2026].map((y, k) => ({ label: String(y), return: [-0.19, 0.21, 0.16, 0.18, 0.09][k], benchmark: [-0.182, 0.262, 0.249, 0.177, 0.079][k] })),
  curve: weeks.slice(-250).map((date, i) => ({ date, value_cents: Math.round(1_000_000 * 1.086 ** (i / 50)), benchmark_cents: Math.round(1_000_000 * 1.135 ** (i / 50)) })),
}

const investDays = days(45)
/** Monthly investing with real money, armed, two months bought. */
export const monthlyInvesting = {
  mode: 'live', dry_run: false, connected: true, cash_cents: 61_240, checked_at: '2026-12-18T20:55:00Z',
  plans: [
    { id: 1, name: 'Whole market', holdings: [{ symbol: 'VTI', weight_bps: 6000 }, { symbol: 'VXUS', weight_bps: 3000 }, { symbol: 'BND', weight_bps: 1000 }], amount_cents: 10_000, day: 1, on: true,
      value_cents: 20_412, cost_cents: 19_958, test: { from: '2016-12-19', to: '2026-12-18', per_year: 0.112, worst_drop: 0.29, benchmark_per_year: 0.141, benchmark_worst_drop: 0.34 },
      next_date: '2027-01-04', month_bought: true, next_parts: [{ symbol: 'VTI', amount_cents: 5_962, spent_cents: 0 }, { symbol: 'VXUS', amount_cents: 3_003, spent_cents: 0 }, { symbol: 'BND', amount_cents: 1_035, spent_cents: 0 }] },
    { id: 2, name: 'S&P 500', holdings: [{ symbol: 'SPY', weight_bps: 10_000 }], amount_cents: 5_000, day: 15, on: true,
      value_cents: 5_061, cost_cents: 4_992, test: { from: '2016-12-19', to: '2026-12-18', per_year: 0.141, worst_drop: 0.34, benchmark_per_year: 0.141, benchmark_worst_drop: 0.34 },
      next_date: '2027-01-15', month_bought: true, next_parts: [{ symbol: 'SPY', amount_cents: 5_000, spent_cents: 0 }] },
  ],
  limit_cents: 100_000, monthly_cents: 15_000,
  lock: { armed: true, armed_at: '2026-11-01T15:00:00Z', amount_cents: 15_000, limit_cents: 100_000 },
  phrase: 'ARM MONTHLY INVESTING WITH $150.00 A MONTH UP TO $1000.00', can_arm: false,
  requirements: [
    { title: 'Dry run switched off', met: true, detail: 'Orders can be sent once armed.' },
    { title: 'Its own live Alpaca account', met: true, detail: 'Connected, $612.40 to invest.' },
    { title: 'A plan that is switched on', met: true, detail: 'Saved.' },
    { title: 'A month bought on Alpaca paper first', met: true, detail: '$99.82 bought for 2026-10.' },
    { title: 'Every plan\'s mix looked up on past prices', met: true, detail: 'Whole market, 2016-12-19 to 2026-12-18: +11.2% a year, worst drop 29%. SPY: +14.1%, worst drop 34%. S&P 500, 2016-12-19 to 2026-12-18: +14.1% a year, worst drop 34%. SPY: +14.1%, worst drop 34%.' },
    { title: 'The account holds exactly what the app bought', met: true, detail: 'Checked.' },
    { title: 'Alerts reach a phone (ntfy)', met: true, detail: 'ntfy topic configured.' },
  ],
  problems: [], halted: false,
  totals: { value_cents: 25_473, cost_cents: 24_950, gain_cents: 523, return: 0.021, benchmark_cents: 25_571, benchmark_return: 0.0249, realized_cents: 0 },
  holdings: [
    { plan: 1, symbol: 'VTI', qty: 0.342118, cost_cents: 11_976, value_cents: 12_290 },
    { plan: 1, symbol: 'VXUS', qty: 0.801442, cost_cents: 5_986, value_cents: 6_121 },
    { plan: 1, symbol: 'BND', qty: 0.268103, cost_cents: 1_996, value_cents: 2_001 },
    { plan: 2, symbol: 'SPY', qty: 0.068812, cost_cents: 4_992, value_cents: 5_061 },
  ],
  purchases: [
    { plan: 2, plan_name: 'S&P 500', period: '2026-12', started_at: '2026-12-15T15:00:00Z', amount_cents: 5_000, spent_cents: 4_992, done: true, parts: [{ symbol: 'SPY', amount_cents: 5_000, spent_cents: 4_992 }] },
    ...['2026-12', '2026-11'].map((period) => ({ plan: 1, plan_name: 'Whole market', period, started_at: `${period}-02T15:00:00Z`, amount_cents: 10_000, spent_cents: 9_979, done: true, parts: [['VTI', 5_988], ['VXUS', 2_993], ['BND', 998]].map(([symbol, spent_cents]) => ({ symbol, amount_cents: spent_cents, spent_cents })) })),
  ],
  orders: [], dry_runs: [], market_open: true, benchmark: 'SPY',
  points: investDays.map((date, i) => {
    const cost = date < '2026-12-01' ? 9_979 : 19_958
    return { date, cost_cents: cost, value_cents: Math.round(cost * (1 + i * 0.0005 + Math.sin(i / 4) * 0.006)), benchmark_cents: Math.round(cost * (1 + i * 0.00062 + Math.sin(i / 4) * 0.008)) }
  }),
  mixes: portfoliosView.mixes,
}
