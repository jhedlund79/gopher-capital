import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { canActivate, sourceLabel } from '@/lib/lab'
import { resetTokenCache } from '@/lib/token'
import { LabPage } from '@/pages/LabPage'
import type { LabEvaluation, LabMetrics, LabOverview, RuleStrategy } from '@/types/api'

vi.mock('@/components/EquityCurve', () => ({ EquityCurve: () => <div data-testid="equity-chart" /> }))

const m = (ret: number, trades: number): LabMetrics => ({
  trades, wins: Math.ceil(trades / 2), losses: Math.floor(trades / 2), win_rate: 0.5, profit_factor: 1.4, net_pnl_cents: ret * 1000,
  return_pct: ret, expectancy_cents: 10, max_drawdown_cents: 500, max_drawdown_pct: 2.5, fees_cents: 20, signals: trades,
  entries_rejected: 1, buy_hold_return_pct: 1.2,
})
const ev = (passed: boolean): LabEvaluation => ({
  strategy_id: 'x', spec_hash: 'h', symbols: ['AAPL', 'MSFT'], from: '2026-01-02', to: '2026-12-18', feed: 'sip', oos_pct: 30,
  in_sample: { run_id: 'bt1', from: '2026-01-02', to: '2026-09-01', sessions: 170, metrics: m(4.2, 40), equity: null },
  out_of_sample: { run_id: 'bt2', from: '2026-09-02', to: '2026-12-18', sessions: 75, metrics: m(passed ? 2.1 : -1.5, 12), equity: null },
  score: passed ? 2.6 : -101, passed, reasons: passed ? [] : ['out-of-sample net P&L -$15.00 is not positive'], score_rule: 'rule',
  warnings: [], evaluated_at: '2026-12-20T12:00:00Z', duration_ms: 4200,
})
const rule = (id: string, name: string, status: RuleStrategy['status'], passed: boolean, source = 'lab:ai'): RuleStrategy => ({
  id, spec_hash: 'h', name, spec: { version: 1, name }, rules: [`Enter when ${name} triggers.`, 'Stop: 1.5 × ATR(14) below entry.'],
  status, source, model: source === 'lab:ai' ? 'qwen3:8b' : '', rationale: source === 'lab:ai' ? 'Morning trends <b>persist</b>.' : '',
  score: passed ? 2.6 : -101, evaluation: ev(passed), created_at: '2026-12-20T11:00:00Z', updated_at: '2026-12-20T12:00:00Z', enabled: status === 'active',
})
const overview = (): LabOverview => ({
  current: null,
  strategies: [rule('rules-morning-trend-aaaaaa', 'Morning trend', 'candidate', true), rule('rules-vwap-reclaim-bbbbbb', 'VWAP reclaim', 'rejected', false, 'lab:seed')],
  runs: [{ id: 'lab_1', trigger: 'manual', status: 'done', started_at: '2026-12-20T11:00:00Z', use_ai: true, model: 'qwen3:8b', max: 3,
    candidates: [{ strategy_id: 'rules-morning-trend-aaaaaa', name: 'Morning trend', source: 'lab:ai', outcome: 'evaluated', passed: true, score: 2.6 }],
    notes: [], steps_done: 1, steps_total: 1 }],
  ai_ready: true, model: 'qwen3:8b',
  gates: { min_trades: 10, min_oos_trades: 5, min_oos_profit_factor: 1.1, max_oos_drawdown_pct: 15, require_is_profit: true, require_oos_profit: true },
  score_rule: 'rule', oos_pct: 30,
  plan: { symbols: ['AAPL', 'MSFT'], from: '2026-01-02', to: '2026-12-18', in_from: '2026-01-02', in_to: '2026-09-01', out_from: '2026-09-02', out_to: '2026-12-18', in_sessions: 170, out_sessions: 75 },
  plan_error: '', features: ['close'],
})

let fetchMock: ReturnType<typeof vi.fn>
let data: LabOverview
beforeEach(() => {
  resetTokenCache()
  data = overview()
  fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const json = (v: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(v), { status }))
    if (url.endsWith('/auth/local-token')) return json({ token: 'tok', configured: true })
    if (url === '/api/v1/lab') return json(data)
    if (url.startsWith('/api/v1/lab/runs/')) return json({ ...data.runs[0], attempts: [{ n: 1, model: 'qwen3:8b', system: 's', prompt: 'PROMPT', response: '{"strategies":[]}', valid: 1, errors: [], latency_ms: 2100, prompt_tokens: 900, completion_tokens: 300 }] })
    if (url.startsWith('/api/v1/lab/strategies/') && init?.method === 'POST') {
      const id = url.split('/')[5]
      return json({ ...data.strategies.find((r) => r.id === id), status: url.endsWith('/activate') ? 'active' : 'retired' })
    }
    if (url.startsWith('/api/v1/lab/strategies/')) return json(data.strategies.find((r) => r.id === decodeURIComponent(url.split('/')[5])))
    if (url === '/api/v1/lab/run') return json({ ...data.runs[0], id: 'lab_2', status: 'running' }, 202)
    return json({ error: 'unexpected' }, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

const page = () => render(<TooltipProvider><LabPage /></TooltipProvider>)

describe('LabPage', () => {
  it('lists rule strategies with in- and out-of-sample results and explains the best one', async () => {
    page()
    const detail = await screen.findByTestId('lab-detail')
    const rows = screen.getAllByRole('row').filter((r) => r.getAttribute('aria-selected') !== null)
    expect(rows).toHaveLength(2)
    expect(within(rows[0]).getByText('Local AI · qwen3:8b')).toBeInTheDocument()
    expect(within(rows[0]).getByText('+2.10%')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Built-in seed')).toBeInTheDocument()
    expect(within(detail).getByTestId('lab-rules')).toHaveTextContent('Enter when Morning trend triggers.')
    // The model's rationale is shown as text, never as HTML.
    expect(within(detail).getByTestId('lab-rationale')).toHaveTextContent('Morning trends <b>persist</b>.')
    expect(within(detail).getByText('Passed every evaluation gate')).toBeInTheDocument()
    expect(screen.getByText('170 sessions · the AI sees these results')).toBeInTheDocument()
  })

  it('activates a passing candidate with the token and offers no activation for a rejected one', async () => {
    page()
    const detail = await screen.findByTestId('lab-detail')
    await waitFor(() => expect(within(detail).getByRole('button', { name: /Activate/ })).toBeEnabled())
    fireEvent.click(within(detail).getByRole('button', { name: /Activate/ }))
    await waitFor(() => {
      const call = fetchMock.mock.calls.find((c) => String(c[0]).endsWith('/activate'))
      expect(call).toBeDefined()
      expect((call?.[1] as RequestInit).headers).toMatchObject({ Authorization: 'Bearer tok' })
    })
    fireEvent.click(screen.getByText('VWAP reclaim'))
    const rejected = await screen.findByText(/Failed: out-of-sample net P&L/)
    expect(within(rejected.closest('[data-testid=lab-detail]') as HTMLElement).queryByRole('button', { name: /Activate/ })).toBeNull()
  })

  it('starts a lab run and shows the model transcript of a past run', async () => {
    page()
    await screen.findByTestId('lab-detail')
    await waitFor(() => expect(screen.getByTestId('lab-run')).toBeEnabled())
    fireEvent.click(screen.getByTestId('lab-run'))
    await waitFor(() => {
      const call = fetchMock.mock.calls.find((c) => c[0] === '/api/v1/lab/run')
      expect(JSON.parse(String((call?.[1] as RequestInit).body))).toEqual({ no_ai: false })
    })
    fireEvent.click(screen.getByText('1 proposal · 1 passed · manual'))
    expect(await screen.findByText('Prompt: history summary and rule language')).toBeInTheDocument()
    expect(screen.getByText('1 valid spec')).toBeInTheDocument()
  })

  it('explains when there is no history to test on', async () => {
    data = { ...overview(), plan: null, plan_error: 'not enough stored history', strategies: [], runs: [] }
    page()
    expect(await screen.findByText('No history to test on yet')).toBeInTheDocument()
    expect(screen.getByTestId('lab-run')).toBeDisabled()
  })
})

describe('lab helpers', () => {
  it('labels sources and gates activation', () => {
    expect(sourceLabel({ source: 'lab:seed' })).toBe('Built-in seed')
    expect(sourceLabel({ source: 'lab:ai', model: 'm' })).toBe('Local AI · m')
    expect(canActivate({ status: 'candidate', evaluation: ev(true) })).toBe(true)
    expect(canActivate({ status: 'retired', evaluation: ev(true) })).toBe(true)
    expect(canActivate({ status: 'candidate', evaluation: ev(false) })).toBe(false)
    expect(canActivate({ status: 'rejected', evaluation: ev(true) })).toBe(false)
    expect(canActivate({ status: 'candidate' })).toBe(false)
  })
})
