// Illustrative fixture for the Long-term picks page (screens only; not real data).
const syms = ['NVDA', 'AVGO', 'META', 'GE', 'JPM', 'NFLX', 'COST', 'ANET', 'GS', 'WMT']
const cfg = {
  universe: Array.from({ length: 110 }, (_, i) => `S${i}`), benchmark: 'SPY', top_n: 10,
  weights: { momentum: 0.45, trend: 0.2, volatility: 0.2, drawdown: 0.15 }, require_uptrend: true, cost_bps: 10,
  news_weight: 0.5, news_veto: true, news_candidates: 20, news_days: 30, holdings: ['AXP'],
}
const cand = (symbol: string, i: number) => {
  const mom = 0.9 - i * 0.06
  const score = Number((2.1 - i * 0.14).toFixed(2))
  const n = i === 3 ? { score: -0.4, red_flag: false, summary: 'Supply-chain delays cited in two downgrades.' }
    : { score: i % 3 === 0 ? 0.6 : 0.2, red_flag: false, summary: 'Steady demand and raised full-year guidance.' }
  return {
    symbol, rank: i + 1, score, price_score: score - n.score * 0.5, news_adjustment: n.score * 0.5, eligible: true,
    factors: { momentum_12_1: mom, return_1m: 0.03, trend: 0.08 + (10 - i) * 0.015, volatility: 0.22 + (i % 4) * 0.06, max_drawdown: 0.09 + (i % 5) * 0.03, close: 100 + i * 37 },
    z: { momentum: 2 - i * 0.2, trend: 1, volatility: (i % 4) - 1.5, drawdown: 0 },
    reasons: [`Up ${Math.round(mom * 100)}% over the past year (not counting the last month)`, 'Above its 200-day average', 'Volatility about average for the list', 'Worst drop in the past year: 14%', `News: ${n.summary}`],
    news: { ...n, headlines: [`${symbol} raises outlook on strong demand`, `${symbol} announces buyback`], model: 'qwen3.8:27b' },
  }
}
const top = syms.map(cand)
const axp = {
  ...cand('AXP', 22), rank: 23, score: 0.31, eligible: true,
  factors: { momentum_12_1: 0.21, return_1m: 0.01, trend: 0.05, volatility: 0.24, max_drawdown: 0.13, close: 312.4 },
  reasons: ['Up 21% over the past year (not counting the last month)', '5% above its 200-day average', 'Volatility 24% a year, about average swings for the list', 'Worst drop in the past year: 13%', 'News: Card spending growth steady; no major issues in recent headlines.'],
  news: { score: 0.1, red_flag: false, summary: 'Card spending growth steady; no major issues in recent headlines.', headlines: ['American Express card spending rises 7%'], model: 'qwen3.8:27b' },
  in_top: false, out_of: 84, standing: 'Ranks #23 of 84: upper half of the list, but outside the top 10.',
}
const curve = (() => {
  const out = []
  let s = 10000
  let b = 10000
  const d = new Date('2022-01-03T12:00:00Z')
  for (let k = 0; k < 1250; k++) {
    const day = d.getUTCDay()
    if (day !== 0 && day !== 6) {
      const m = Math.sin(k / 40) * 0.004
      s *= 1 + 0.0006 + m * 1.3
      b *= 1 + 0.00045 + m
      out.push({ date: d.toISOString().slice(0, 10), strategy: Math.round(s * 100) / 100, benchmark: Math.round(b * 100) / 100 })
    }
    d.setUTCDate(d.getUTCDate() + 1)
  }
  return out
})()

const forward = curve.slice(-60)
const portfolio = {
  active: true, started_at: '2026-09-28T21:00:00Z', capital_cents: 100_000, benchmark: 'SPY', cash_cents: 1, basis_date: '2026-12-02',
  positions: ['NVDA', 'LLY', 'COST', 'GE'].map((symbol, i) => ({ symbol, cost_cents: 26_000, value_cents: 26_000 + [900, -350, 420, 610][i] })),
  points: forward.map((p) => ({ date: p.date, value_cents: Math.round((p.strategy / forward[0].strategy) * 99_900), benchmark_cents: Math.round((p.benchmark / forward[0].benchmark) * 99_900) })),
  trades: [
    { signal_date: '2026-09-28', trade_date: '2026-09-29', bought: ['NVDA', 'LLY', 'COST', 'WMT'], sold: [], turnover: 1, cost_cents: 100, news_errors: 0 },
    { signal_date: '2026-12-01', trade_date: '2026-12-02', bought: ['GE'], sold: ['WMT'], turnover: 0.5, cost_cents: 52, news_errors: 0 },
  ],
  stats: { value_cents: 105_580, return: 0.0558, benchmark_value_cents: 103_120, benchmark_return: 0.0312, max_drawdown: 0.041, benchmark_max_drawdown: 0.028, trading_days: 60, costs_cents: 152 },
}

export const longtermView = {
  portfolio,
  available: true, ai_ready: true, config: cfg, status: { running: false },
  ranking: {
    as_of: '2026-12-18', generated_at: new Date(Date.now() - 20 * 60_000).toISOString(), feed: 'sip', config: cfg,
    top, holdings: [axp], all: [...top, axp], eligible: 84, news_used: true, news_checked: 21, news_errors: 0,
    benchmark_return_1y: 0.14, disclaimer: 'Research only',
  },
  backtest: {
    from: '2022-01-03', to: curve.at(-1)?.date, benchmark: 'SPY', top_n: 10, cost_bps: 10,
    strategy: { total_return: curve.at(-1)!.strategy / 10000 - 1, cagr: 0.16, max_drawdown: 0.27, volatility: 0.24, sharpe: 0.78 },
    benchmark_stats: { total_return: curve.at(-1)!.benchmark / 10000 - 1, cagr: 0.12, max_drawdown: 0.25, volatility: 0.18, sharpe: 0.71 },
    periods_beat: 33, periods: 59, avg_turnover: 0.42, curve, rebalances: [],
    years: [2022, 2023, 2024, 2025, 2026].map((y, i) => ({ year: y, strategy: [-0.21, 0.31, 0.28, 0.12, 0.19][i], benchmark: [-0.18, 0.26, 0.25, 0.16, 0.14][i] })),
    news_included: false,
    caveats: [
      'Survivorship bias: the list is today\u2019s large companies, so stocks that fell out of it are missing and results look better than they would have.',
      'News is not replayed: the backtest tests the price ranking only; the live list also uses the local AI\u2019s news score.',
      'Prices are split- and dividend-adjusted closes; trades fill at the close after each month-end with the set cost, no taxes.',
      'Past performance does not predict future returns. This is research, not financial advice.',
    ],
  },
}
