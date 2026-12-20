import type { Leaderboard } from '@/types/api'

/** A leaderboard with a primary model and two shadow models. */
export function leaderboardFixture(): Leaderboard {
  const base = {
    invalid: 0, invalid_rate: 0, buys: 0, holds: 0, sells: 0, no_actions: 0, agreement_n: 0, agreement_pct: null,
    vetoed_wins: 0, vetoed_losses: 0, approved_wins: 0, approved_losses: 0, active: true,
  }
  return {
    generated_at: '2026-12-21T17:00:00Z', since: '2026-11-21T17:00:00Z', min_confidence: 0.6, primary_model: 'qwen3.8:27b',
    shadow_models: ['llama3.2:3b', 'gemma3:12b'], signals: 42, resolved: 36,
    baseline: { resolved: 36, wins: 16, win_rate_pct: 44.4, avg_return_pct: -0.08 },
    models: [
      { ...base, rank: 1, model: 'gemma3:12b', role: 'shadow', verdicts: 42, resolved: 36, correct: 25, accuracy_pct: 69.4, lift_pct: 25,
        approvals: 14, buys: 17, holds: 21, no_actions: 2, invalid: 2, invalid_rate: 0.048, approved_wins: 10, approved_losses: 4,
        vetoed_wins: 6, vetoed_losses: 16, precision_pct: 71.4, avg_approved_return_pct: 0.41, agreement_n: 42, agreement_pct: 78.6,
        avg_latency_ms: 4200, p95_latency_ms: 7900, last_verdict_at: '2026-12-21T16:55:00Z' },
      { ...base, rank: 2, model: 'qwen3.8:27b', role: 'primary', verdicts: 42, resolved: 36, correct: 23, accuracy_pct: 63.9, lift_pct: 19.5,
        approvals: 18, buys: 20, holds: 20, sells: 1, no_actions: 1, approved_wins: 11, approved_losses: 7, vetoed_wins: 5, vetoed_losses: 13,
        precision_pct: 61.1, avg_approved_return_pct: 0.22, avg_latency_ms: 9100, p95_latency_ms: 14200, last_verdict_at: '2026-12-21T16:55:00Z' },
      { ...base, rank: 3, model: 'llama3.2:3b', role: 'shadow', verdicts: 40, resolved: 34, correct: 15, accuracy_pct: 44.1, lift_pct: -0.6,
        approvals: 31, buys: 33, holds: 4, invalid: 3, invalid_rate: 0.075, approved_wins: 14, approved_losses: 17, vetoed_wins: 2, vetoed_losses: 1,
        precision_pct: 45.2, avg_approved_return_pct: -0.06, agreement_n: 40, agreement_pct: 55, avg_latency_ms: 1300, p95_latency_ms: 2100,
        last_verdict_at: '2026-12-21T16:55:00Z' },
    ],
    recent: [
      { uid: 'a', symbol: 'NVDA', at: '2026-12-21T16:50:00Z', outcome: { known: false, win: false, return_pct: 0, source: 'pending' },
        verdicts: { 'qwen3.8:27b': { action: 'BUY', confidence: 0.72, valid: true, approves: true, latency_ms: 8800, shadow: false },
          'gemma3:12b': { action: 'BUY', confidence: 0.66, valid: true, approves: true, latency_ms: 4100, shadow: true },
          'llama3.2:3b': { action: 'BUY', confidence: 0.81, valid: true, approves: true, latency_ms: 1200, shadow: true } } },
      { uid: 'b', symbol: 'AAPL', at: '2026-12-21T15:20:00Z', outcome: { known: true, win: false, return_pct: -0.62, source: 'trade' },
        verdicts: { 'qwen3.8:27b': { action: 'BUY', confidence: 0.64, valid: true, approves: true, latency_ms: 9300, shadow: false },
          'gemma3:12b': { action: 'HOLD', confidence: 0.55, valid: true, approves: false, latency_ms: 4300, shadow: true },
          'llama3.2:3b': { confidence: 0, valid: false, approves: false, latency_ms: 30000, shadow: true, error: 'invalid JSON' } } },
      { uid: 'c', symbol: 'MSFT', at: '2026-12-21T14:55:00Z', outcome: { known: true, win: true, return_pct: 0.84, source: 'replay', exit: 'target' },
        verdicts: { 'qwen3.8:27b': { action: 'HOLD', confidence: 0.5, valid: true, approves: false, latency_ms: 9000, shadow: false },
          'gemma3:12b': { action: 'BUY', confidence: 0.7, valid: true, approves: true, latency_ms: 4000, shadow: true },
          'llama3.2:3b': { action: 'BUY', confidence: 0.9, valid: true, approves: true, latency_ms: 1100, shadow: true } } },
    ],
  }
}
