// Strategy lab fixtures (GET /lab, /lab/strategies/{id}, /lab/runs/{id}).

function curve(from: string, days: number, start: number, drift: number, seed: number) {
  const out = []
  let eq = start
  const t0 = Date.parse(`${from}T21:00:00Z`)
  for (let i = 0; i < days; i++) {
    eq += Math.round(drift + Math.sin((i + seed) / 3.1) * 260 + Math.cos((i * seed) / 7) * 120)
    out.push({ time: new Date(t0 + i * 86_400_000).toISOString(), equity_cents: eq })
  }
  return out
}

const metrics = (ret: number, trades: number, pf: number, dd: number) => ({
  trades, wins: Math.round(trades * 0.55), losses: trades - Math.round(trades * 0.55), win_rate: 0.55, profit_factor: pf,
  net_pnl_cents: Math.round(ret * 1000), return_pct: ret, expectancy_cents: Math.round((ret * 1000) / Math.max(1, trades)),
  max_drawdown_cents: Math.round(dd * 1000), max_drawdown_pct: dd, fees_cents: trades * 4, signals: trades + 6, entries_rejected: 3,
  buy_hold_return_pct: 3.4,
})

function evaluation(id: string, isRet: number, oosRet: number, oosTrades: number, passed: boolean, reasons: string[], withCurves: boolean, seed: number) {
  return {
    strategy_id: id, spec_hash: 'a1b2c3d4e5f60718', symbols: ['AAPL', 'AMD', 'META', 'MSFT', 'NVDA', 'QQQ', 'SPY', 'TSLA'],
    from: '2026-01-02', to: '2026-12-18', feed: 'sip', oos_pct: 30,
    in_sample: { run_id: 'bt_is', from: '2026-01-02', to: '2026-08-28', sessions: 166, metrics: metrics(isRet, 58, 1.42, 4.1),
      equity: withCurves ? curve('2026-01-02', 166, 100000, (isRet * 1000) / 166, seed) : null },
    out_of_sample: { run_id: 'bt_oos', from: '2026-08-31', to: '2026-12-18', sessions: 76, metrics: metrics(oosRet, oosTrades, passed ? 1.31 : 0.82, 3.2),
      equity: withCurves ? curve('2026-08-31', 76, 100000, (oosRet * 1000) / 76, seed + 2) : null },
    score: passed ? +(oosRet - 1.6 + isRet / 4).toFixed(3) : -101.2, passed, reasons,
    score_rule: 'out-of-sample return % − 0.5 × out-of-sample max drawdown % + 0.25 × in-sample return %, × min(1, out-of-sample trades ÷ 20); failed gates subtract 100',
    warnings: [], evaluated_at: '2026-12-20T15:12:00Z', duration_ms: 18400,
  }
}

function strategies(withCurves: boolean) {
  return [
    { id: 'rules-late-morning-trend-3f9a2c', spec_hash: '3f9a2c1d7e', name: 'Late-morning trend', status: 'active', status_reason: 'activated by api',
      source: 'lab:ai', model: 'qwen3:14b', enabled: true, score: 3.91,
      rationale: 'After the opening auction noise settles, stocks holding above VWAP with a rising 9/21 EMA spread and above-average volume tend to keep trending into lunch. An ATR stop below the entry keeps losses small when the trend fails.',
      rules: ['Enter long when all of: EMA(9) is above EMA(21); close is above session VWAP; relative volume (10 sessions) is at least 1.2; RSI(14) is between 52 and 72.',
        'Only between 45 and 150 minutes after the open.', 'Stop: 1.5 × ATR(14) below the entry.', 'Target: 2 R.', 'Exit early when close crosses below VWAP.', 'Exit after 120 minutes at most; always flat 10 minutes before the close.'],
      spec: { version: 1, name: 'Late-morning trend', entry: { all: [{ left: { feature: 'ema', period: 9 }, op: '>', right: { feature: 'ema', period: 21 } }] }, stop: { type: 'atr', value: 1.5, period: 14 }, target: { type: 'r_multiple', value: 2 } },
      evaluation: evaluation('rules-late-morning-trend-3f9a2c', 6.2, 3.9, 24, true, [], withCurves, 1),
      created_at: '2026-12-20T15:02:00Z', updated_at: '2026-12-20T15:20:00Z' },
    { id: 'rules-pullback-to-ema-51be0a', spec_hash: '51be0a7c22', name: 'Pullback to EMA', status: 'candidate', status_reason: 'passed every evaluation gate',
      source: 'lab:seed', model: '', enabled: false, score: 1.42, rationale: 'Trend-following entry on a shallow pullback: in an established uptrend above VWAP, buy when price dips to the 20-bar EMA without RSI breaking down.',
      rules: ['Enter long when all of: EMA(20) is above EMA(50); close is above session VWAP; low is at or below EMA(20) × 1.001; RSI(14) is above 45.', 'Stop: 1.25 × ATR(14) below the entry.', 'Target: 1.5 R.'],
      spec: { version: 1, name: 'Pullback to EMA' }, evaluation: evaluation('rules-pullback-to-ema-51be0a', 3.1, 1.6, 14, true, [], withCurves, 4),
      created_at: '2026-12-20T15:01:00Z', updated_at: '2026-12-20T15:10:00Z' },
    { id: 'rules-gap-and-go-77c1de', spec_hash: '77c1de', name: 'Gap and go', status: 'rejected', status_reason: 'out-of-sample net P&L -$8.40 is not positive',
      source: 'lab:ai', model: 'qwen3:14b', enabled: false, score: -101.2, rationale: 'Modest gap-ups that hold above the prior close often continue.',
      rules: ['Enter long when all of: gap is between 1% and 6%; close is above today\'s high so far; close is above session VWAP.', 'Stop: 1.5% below the entry.', 'Target: 3% above the entry.'],
      spec: { version: 1, name: 'Gap and go' },
      evaluation: evaluation('rules-gap-and-go-77c1de', 2.4, -0.84, 9, false, ['out-of-sample net P&L -$8.40 is not positive', 'out-of-sample profit factor 0.82 is below 1.10'], withCurves, 7),
      created_at: '2026-12-20T15:03:00Z', updated_at: '2026-12-20T15:14:00Z' },
  ]
}

const run = {
  id: 'lab_8c1f2e', trigger: 'manual', status: 'done', started_at: '2026-12-20T15:00:00Z', finished_at: '2026-12-20T15:20:00Z', use_ai: true,
  model: 'qwen3:14b', max: 3, notes: [], steps_done: 3, steps_total: 3,
  candidates: [
    { strategy_id: 'rules-late-morning-trend-3f9a2c', name: 'Late-morning trend', source: 'lab:ai', outcome: 'evaluated', status: 'candidate', score: 3.91, passed: true },
    { strategy_id: 'rules-gap-and-go-77c1de', name: 'Gap and go', source: 'lab:ai', outcome: 'evaluated', status: 'rejected', score: -101.2, passed: false },
  ],
}

export function labFixture(p: string): unknown {
  if (p === '/lab') {
    return {
      current: null, strategies: strategies(false), runs: [run], ai_ready: true, model: 'qwen3:14b',
      gates: { min_trades: 10, min_oos_trades: 5, min_oos_profit_factor: 1.1, max_oos_drawdown_pct: 15, require_is_profit: true, require_oos_profit: true },
      score_rule: 'out-of-sample return % …', oos_pct: 30,
      plan: { symbols: ['AAPL', 'AMD', 'META', 'MSFT', 'NVDA', 'QQQ', 'SPY', 'TSLA'], from: '2026-01-02', to: '2026-12-18', in_from: '2026-01-02', in_to: '2026-08-28',
        out_from: '2026-08-31', out_to: '2026-12-18', in_sessions: 166, out_sessions: 76 },
      plan_error: '', features: ['close', 'ema', 'vwap'],
    }
  }
  if (p.startsWith('/lab/strategies/')) return strategies(true).find((s) => s.id === decodeURIComponent(p.split('/')[3]))
  if (p.startsWith('/lab/runs/')) {
    return { ...run, attempts: [{ n: 1, model: 'qwen3:14b', system: 'You are a quantitative researcher…', prompt: '# Rule language\n…\n# Data available for testing\nStored 5-minute bars from 2026-01-02 to 2026-12-18 for 8 symbols…',
      response: '{"strategies":[{"rationale":"After the opening auction noise settles…","spec":{"version":1,"name":"Late-morning trend"}}]}',
      valid: 2, errors: ['strategies[2]: entry: period 400 is out of range 2..200'], latency_ms: 41200, prompt_tokens: 3812, completion_tokens: 940 }] }
  }
  return undefined
}
