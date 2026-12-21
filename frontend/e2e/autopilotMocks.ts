// Fixtures for the Autopilot page (GET /autopilot, /history, /candidates).
const now = Date.now()
const iso = (msAgo: number) => new Date(now - msAgo).toISOString()
const seg = (net: number, trades: number, dd: number, from = '2026-01-02', to = '2026-09-30', sessions = 186) => ({
  from, to, sessions, trades, net_pnl_cents: net, return_pct: net / 1000, win_rate: 0.52, profit_factor: 1.3,
  max_drawdown_cents: dd, max_drawdown_pct: dd / 1000, starting_capital_cents: 100000,
})
const split = { symbols: ['AAPL', 'AMD', 'NVDA', 'SPY'], in_from: '2026-01-02', in_to: '2026-09-30', out_from: '2026-10-01', out_to: '2026-12-18', in_sessions: 186, out_sessions: 54 }
const base = { in_sample: seg(1240, 61, 820), out_of_sample: seg(310, 19, 540, '2026-10-01', '2026-12-18', 54) }
const cand = (net: number, oos: number | undefined, trades: number) => ({
  in_sample: seg(net, trades, 760), out_of_sample: oos === undefined ? undefined : seg(oos, 21, 500, '2026-10-01', '2026-12-18', 54),
})
const c = (id: string, source: string, model?: string) => ({ id, kind: 'params', strategy_id: 'momentum', source, model, created_at: iso(3 * 3600_000) })

const promotion = {
  id: 12, created_at: iso(3 * 3600_000), updated_at: iso(600_000), action: 'promote', status: 'monitoring', run_id: 'ap_3c1d', source: 'tuner:search',
  kind: 'params', strategy_id: 'momentum', candidate: c('s-04', 'tuner:search'),
  before: { rsi_min: 50, atr_stop_mult: 1.5, ema_fast: 9 }, after: { rsi_min: 54, atr_stop_mult: 1.7, ema_fast: 9 },
  diff: [{ key: 'rsi_min', from: 50, to: 54 }, { key: 'atr_stop_mult', from: 1.5, to: 1.7 }],
  evidence: { split, baseline: base, candidate: cand(1810, 920, 58), live: { sessions: 1, trades: 3, net_pnl_cents: 140, max_drawdown_cents: 90 },
    expected_per_session_cents: 17, prior_per_session_cents: 6 },
  reasons: ['passed every guardrail'],
  explanation: 'Momentum entries now need RSI ≥ 54 and stops sit a little wider (1.7× ATR). On the held-out 54 sessions this made $9.20 against $3.10 for the old settings, with a smaller drawdown. It will be watched for 5 sessions and rolled back if it underperforms.',
  explanation_model: 'qwen3:8b',
}
const rollback = {
  id: 9, created_at: iso(6 * 86400_000), updated_at: iso(6 * 86400_000), action: 'rollback', status: 'done', related_id: 8, run_id: 'ap_a01', source: 'autopilot',
  kind: 'params', strategy_id: 'orb', candidate: { ...c('a-2', 'tuner:ai', 'qwen3:8b'), strategy_id: 'orb' }, before: { target_r: 2.4 }, after: { target_r: 2 },
  diff: [{ key: 'target_r', from: 2.4, to: 2 }], evidence: { split, baseline: base, candidate: cand(1500, 700, 52), expected_per_session_cents: 13, prior_per_session_cents: 6,
    live: { sessions: 3, trades: 7, net_pnl_cents: -860, max_drawdown_cents: 1020 } },
  reasons: ['drawdown breach: live drawdown $10.20 exceeds $7.50 (1.5× the backtest\'s $5.00)'],
  explanation: 'Change #8 was rolled back: live drawdown $10.20 exceeded 1.5× what the backtest showed. The previous ORB target (2.0R) is back in place.',
}
const rejection = {
  id: 11, created_at: iso(27 * 3600_000), updated_at: iso(27 * 3600_000), action: 'reject', status: 'rejected', run_id: 'ap_99', source: 'tuner:ai', kind: 'params',
  strategy_id: 'momentum', candidate: { ...c('a-1', 'tuner:ai', 'qwen3:8b'), rationale: 'Fewer, stronger entries should cut whipsaws in choppy sessions.' },
  before: {}, after: {}, diff: [{ key: 'volume_mult', from: 1.5, to: 2.1 }],
  evidence: { split, baseline: base, candidate: cand(1390, 180, 34), expected_per_session_cents: 0, prior_per_session_cents: 0 },
  reasons: ['out-of-sample: net P&L $1.80 does not beat the current $3.10 by the required margin (needs $5.10)'],
  explanation: 'No change: the best candidate (tuner:ai) looked better in-sample but did not beat the current settings on the held-out sessions.',
}

const run = {
  id: 'ap_3c1d', trigger: 'nightly', started_at: iso(3 * 3600_000 + 90_000), finished_at: iso(3 * 3600_000), status: 'done',
  outcome: 'Promoted momentum from tuner:search (change #12).', split, baseline: base, change_id: 12, duration_ms: 88_000,
  sources: { 'tuner:search': '6 candidates', 'tuner:ai': '2 candidates', 'lab:ai': 'off (local AI disabled in autopilot settings)' },
  candidates: [
    { candidate: c('s-04', 'tuner:search'), diff: promotion.diff, result: cand(1810, 920, 58), status: 'promoted', reasons: [], rank: 1 },
    { candidate: c('a-1', 'tuner:ai', 'qwen3:8b'), diff: [{ key: 'volume_mult', from: 1.5, to: 2.1 }], result: cand(1620, 240, 40), status: 'failed_guardrails',
      reasons: ['out-of-sample: net P&L $2.40 does not beat the current $3.10 by the required margin (needs $5.10)'], rank: 2 },
    { candidate: c('s-01', 'tuner:search'), diff: [{ key: 'ema_slow', from: 21, to: 26 }], result: cand(1300, undefined, 55), status: 'eligible', reasons: [], rank: 3 },
    { candidate: c('s-02', 'tuner:search'), diff: [{ key: 'rsi_max', from: 70, to: 66 }], result: cand(990, undefined, 49), status: 'screened_out',
      reasons: ['in-sample: net P&L $9.90 does not beat the current settings\' $12.40'], rank: 4 },
    { candidate: c('s-03', 'tuner:search'), diff: [{ key: 'volume_mult', from: 1.5, to: 3.4 }], result: {}, status: 'rejected',
      reasons: ['volume_mult: moves 1.9, more than the 0.75 allowed per cycle'] },
  ],
}

const status = {
  settings: { enabled: true, paused: false, nightly: true, weekly: true, use_ai: true, nightly_candidates: 8, weekly_candidates: 24, oos_pct: 30, min_trades: 6,
    margin_pct: 10, margin_cents: 200, max_drawdown_worsen_pct: 10, max_step_pct: 25, cooldown_hours: 72, monitor_sessions: 5, rollback_drawdown_mult: 1.5,
    require_approval: false, max_drift_pct: 50, holdout_budget: 40, consistency_blocks: 3 },
  approval_required: false, anchors: { momentum: { rsi_min: 50 } }, holdout: { out_from: '2026-11-20', out_sessions: 21, peeks: 9 },
  next_run: new Date(now + 5 * 3600_000).toISOString(), next_run_kind: 'nightly', last_run: run, monitoring: promotion, recent: promotion,
  sources: ['tuner:search', 'tuner:ai'], bounds: {}, counts: { promote: 3, rollback: 1, revert: 0, reject: 5 },
  never_tuned: ['Daily loss limit', 'Per-trade risk cap ($5)', 'Max exposure (≤ starting capital)', 'Max position value', 'Max open positions',
    'Max trades per day', 'Emergency stop / kill switch', 'Live trading (always off)'],
}

export function autopilotFixture(p: string): unknown {
  switch (p) {
    case '/autopilot': return status
    case '/autopilot/history': return { changes: [promotion, rejection, rollback] }
    case '/autopilot/candidates': return { run, running: false }
    default: return undefined
  }
}
