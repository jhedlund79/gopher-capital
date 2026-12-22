import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { AutopilotBanner, AutopilotPage } from '@/pages/AutopilotPage'
import type { AutopilotChange, AutopilotRun, AutopilotSegment, AutopilotStatus } from '@/types/api'

const seg = (net: number, trades = 12, dd = 300): AutopilotSegment => ({
  from: '2026-09-01', to: '2026-10-15', sessions: 30, trades, net_pnl_cents: net, return_pct: net / 1000, win_rate: 0.5,
  profit_factor: 1.2, max_drawdown_cents: dd, max_drawdown_pct: dd / 1000, starting_capital_cents: 100000,
})

const promotion: AutopilotChange = {
  id: 7, created_at: new Date(Date.now() - 3600_000).toISOString(), updated_at: new Date().toISOString(),
  action: 'promote', status: 'monitoring', run_id: 'ap_1', source: 'tuner:search', kind: 'params', strategy_id: 'momentum',
  candidate: { id: 'c1', kind: 'params', strategy_id: 'momentum', source: 'tuner:search', created_at: new Date().toISOString() },
  before: { rsi_min: 50 }, after: { rsi_min: 54 }, diff: [{ key: 'rsi_min', from: 50, to: 54 }],
  evidence: {
    baseline: { in_sample: seg(500), out_of_sample: seg(200) }, candidate: { in_sample: seg(900), out_of_sample: seg(800) },
    expected_per_session_cents: 26, prior_per_session_cents: 6,
  },
  reasons: ['passed every guardrail'], explanation: 'Raising the RSI floor filtered weak entries.', explanation_model: 'qwen3:8b',
}

const rejection: AutopilotChange = { ...promotion, id: 6, action: 'reject', status: 'rejected', explanation: 'No change.', explanation_model: '',
  reasons: ['out-of-sample: net P&L $1.00 is not positive'] }

const run: AutopilotRun = {
  id: 'ap_1', trigger: 'manual', started_at: new Date().toISOString(), status: 'done', outcome: 'Promoted momentum from tuner:search (change #7).',
  baseline: { in_sample: seg(500), out_of_sample: seg(200) }, sources: { 'tuner:search': '6 candidates', 'tuner:ai': '2 candidates' }, duration_ms: 1000,
  candidates: [
    { candidate: { ...promotion.candidate }, diff: promotion.diff, result: promotion.evidence.candidate, status: 'promoted', reasons: [], rank: 1 },
    { candidate: { ...promotion.candidate, id: 'c2', source: 'tuner:ai' }, diff: [{ key: 'rsi_min', from: 50, to: 45 }],
      result: { in_sample: seg(100) }, status: 'screened_out', reasons: ['in-sample: too few trades'], rank: 2 },
  ],
}

const status = (over: Partial<AutopilotStatus> = {}): AutopilotStatus => ({
  settings: { enabled: true, paused: false, nightly: true, weekly: true, use_ai: true, nightly_candidates: 8, weekly_candidates: 24, oos_pct: 30,
    min_trades: 6, margin_pct: 10, margin_cents: 200, max_drawdown_worsen_pct: 10, max_step_pct: 25, cooldown_hours: 72, monitor_sessions: 5,
    rollback_drawdown_mult: 1.5, require_approval: false, max_drift_pct: 50, holdout_budget: 40, consistency_blocks: 3 },
  approval_required: false, anchors: { momentum: { rsi_min: 50 } }, holdout: { out_from: '2026-11-20', out_sessions: 21, peeks: 12 },
  next_run: '2026-12-21T21:45:00Z', next_run_kind: 'nightly', last_run: run, monitoring: promotion, recent: promotion,
  sources: ['tuner:search', 'tuner:ai'], never_tuned: ['Daily loss limit', 'Per-trade risk cap ($5)'], bounds: {}, counts: { promote: 1, reject: 1 },
  ...over,
})

let calls: { url: string; init?: RequestInit }[]
let current: AutopilotStatus
beforeEach(() => {
  calls = []
  current = status()
  resetTokenCache()
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    const body = url.includes('/auth/local-token') ? { token: 'tok', configured: true }
      : url.includes('/autopilot/history') ? { changes: [promotion, rejection] }
      : url.includes('/autopilot/candidates') ? { run, running: false }
      : url.includes('/autopilot/revert/') ? { ...promotion, id: 8, action: 'revert', status: 'done' }
      : url.includes('/autopilot/settings') ? { ...current.settings, ...(JSON.parse(String(init?.body)) as object) }
      : url.includes('/autopilot/run') ? { run_id: 'ap_2' }
      : url.includes('/autopilot/approve/') ? { ...promotion, id: 9, status: 'monitoring' }
      : current
    return Promise.resolve(new Response(JSON.stringify(body), { status: url.includes('/autopilot/run') ? 202 : 200 }))
  }))
})
afterEach(() => vi.unstubAllGlobals())

const page = () => render(<TooltipProvider><AutopilotPage /></TooltipProvider>)

describe('AutopilotPage', () => {
  it('shows status, leaderboard, timeline with diffs and explanations', async () => {
    page()
    await screen.findByText('Candidate leaderboard')
    expect(screen.getByText('Watching change #7 (momentum)')).toBeInTheDocument()
    await screen.findByText('Screened out')
    expect(screen.getByText('Current settings (baseline)')).toBeInTheDocument()
    const card = await screen.findByTestId('change-7')
    expect(within(card).getByText('rsi_min')).toBeInTheDocument()
    expect(within(card).getByText('54')).toBeInTheDocument()
    expect(within(card).getByText('Raising the RSI floor filtered weak entries.')).toBeInTheDocument()
    expect(within(card).getByText(/written by qwen3:8b/)).toBeInTheDocument()
    expect(within(screen.getByTestId('change-6')).getByText('template text')).toBeInTheDocument()
    expect(within(screen.getByTestId('change-6')).queryByRole('button', { name: /Revert/ })).toBeNull()
    expect(screen.getByText('Daily loss limit')).toBeInTheDocument()
  })

  it('shows the holdout budget and approves a proposal with the token', async () => {
    current = status({ approval_required: true, proposed: { ...promotion, id: 9, status: 'proposed' } })
    page()
    const card = await screen.findByTestId('autopilot-proposal')
    expect(card).toHaveTextContent('Proposed change #9')
    expect(screen.getByTestId('overfit-guards')).toHaveTextContent('12 / 40')
    expect(screen.getByText('Winners wait for you (72 h)')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: /Approve and apply/ }))
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/autopilot/approve/9') && c.init?.method === 'POST')).toBe(true))
    const call = calls.find((c) => c.url.endsWith('/autopilot/approve/9'))
    expect((call?.init?.headers as Record<string, string>).Authorization).toBe('Bearer tok')
  })

  it('reverts a promotion with the token after confirmation', async () => {
    vi.stubGlobal('confirm', () => true)
    page()
    const card = await screen.findByTestId('change-7')
    const btn = within(card).getByRole('button', { name: /Revert/ })
    await waitFor(() => expect(btn).toBeEnabled())
    fireEvent.click(btn)
    await waitFor(() => expect(calls.some((c) => c.url === '/api/v1/autopilot/revert/7' && c.init?.method === 'POST')).toBe(true))
    const c = calls.find((x) => x.url === '/api/v1/autopilot/revert/7')
    expect(new Headers(c?.init?.headers).get('Authorization')).toBe('Bearer tok')
  })

  it('runs now and pauses', async () => {
    page()
    const run = await screen.findByRole('button', { name: /Run now/ })
    await waitFor(() => expect(run).toBeEnabled())
    fireEvent.click(run)
    await waitFor(() => expect(calls.some((c) => c.url === '/api/v1/autopilot/run')).toBe(true))
    fireEvent.click(screen.getByRole('button', { name: /Pause/ }))
    await waitFor(() => {
      const c = calls.find((x) => x.url === '/api/v1/autopilot/settings')
      expect(c?.init?.method).toBe('PUT')
      expect(JSON.parse(String(c?.init?.body))).toEqual({ paused: true })
    })
  })

  it('shows the paused reason', async () => {
    current = status({ settings: { ...status().settings, paused: true, paused_reason: 'paused itself after 2 automatic rollbacks in 14 days' } })
    page()
    expect(await screen.findByText('paused itself after 2 automatic rollbacks in 14 days')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Resume/ })).toBeInTheDocument()
  })
})

describe('AutopilotBanner', () => {
  it('links to the autopilot page after a recent change and hides otherwise', async () => {
    const { unmount } = render(<AutopilotBanner />)
    expect(await screen.findByText(/Autopilot changed momentum/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Review or revert' })).toHaveAttribute('href', '#/autopilot')
    unmount()
    current = status({ recent: undefined })
    const { container } = render(<AutopilotBanner />)
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/v1/autopilot').length).toBeGreaterThan(1))
    expect(container).toBeEmptyDOMElement()
  })
})
