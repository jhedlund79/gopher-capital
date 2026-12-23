import type { Page } from '@playwright/test'

import { autopilotFixture } from './autopilotMocks'
import { longtermView } from './longtermMocks'
import { dailyView, mixSimulation, monthlyInvesting, monthlyReports, portfoliosView, rsuView } from './researchMocks'
import { labFixture } from './labMocks'
import { presetFixture, type ProfileId } from './presetMocks'
import { marketContextFixture } from './marketContextMocks'
import { liveFixture, mockLiveEvents } from './liveMocks'
import { productFixture } from './productMocks'
import { scoreboard } from '../src/test/scoreboard'
import { safeguardsFixture } from './safeguardsMocks'
import { setupStatus } from './setupMocks'
import { backtestList, backtestResult, events, fills, orders, simView, trades } from '../src/test/fixtures'

// Deterministic synthetic 5-minute bars for one session (no network).
function bars(symbol: string) {
  const out = []
  let price = symbol === 'AAPL' ? 100 : 400
  const start = Date.parse('2026-12-21T14:30:00Z')
  for (let i = 0; i < 60; i++) {
    const drift = Math.sin(i / 6) * 0.35 + (i > 6 && i < 24 ? 0.12 : -0.02)
    const open = price
    const close = +(open + drift).toFixed(2)
    const high = +(Math.max(open, close) + 0.15 + (i % 3) * 0.05).toFixed(2)
    const low = +(Math.min(open, close) - 0.15 - (i % 4) * 0.04).toFixed(2)
    out.push({ symbol, timeframe: '5Min', start: new Date(start + i * 300_000).toISOString(), open, high, low, close,
      volume: 20_000 + ((i * 7919) % 30_000) })
    price = close
  }
  return out
}

function snapshots() {
  const out = []
  let walk = 100000
  const start = Date.parse('2026-12-21T14:35:00Z')
  for (let i = 0; i < 400; i++) {
    walk += Math.round(Math.sin(i / 17) * 40 + Math.cos(i / 5) * 15 + 3)
    // The walk ends at 101865; ease it to the 100190 the other mocks report as equity.
    const eq = walk - Math.round((1675 * i) / 399)
    out.push({ taken_at: new Date(start + i * 1_800_000).toISOString(), cash_cents: eq, positions_value_cents: 0, equity_cents: eq,
      realized_pnl_cents: eq - 100000, unrealized_pnl_cents: 0, open_positions: 0 })
  }
  return out
}

const market = {
  provider_configured: true, provider: 'alpaca', feed: 'iex', symbols: ['SPY', 'QQQ', 'AAPL', 'MSFT', 'NVDA'], timeframe: '5Min',
  polling_enabled: true, limitations: ['IEX feed: about 2-3% of consolidated volume; prices can differ from the SIP tape.'], history_feed: 'sip',
  history_note: 'History downloads and backtests use the SIP feed (all US exchanges). Alpaca\'s free plan allows SIP history older than 15 minutes; if it refuses, downloads fall back to IEX and say so.',
  market: { now: '2026-12-21T17:00:00Z', is_open: true, calendar_known: true, early_close: false,
    session: { date: '2026-12-21', open: '2026-12-21T14:30:00Z', close: '2026-12-21T21:00:00Z', early_close: false },
    next_close: '2026-12-21T21:00:00Z', next_open: '2026-12-22T14:30:00Z' },
  last_sync: { started_at: '2026-12-21T16:59:30Z', finished_at: '2026-12-21T16:59:31Z', calendar: 'ok', bars: [], ok: true },
}

const health = { status: 'ok', version: 'dev', time: '2026-12-21T17:00:00Z', database: 'ok', schema_version: 5,
  trading_mode: 'simulation', live_trading_enabled: false }

const ai = { mode: 'gate', model: 'qwen3.8:27b', provider: 'ollama', min_confidence: 0.6, reachable: true, model_installed: true,
  installed_models: [{ name: 'qwen3.8:27b', digest: 'x', size: 19e9 }], prompt_version: 'candidate-review-v1', num_ctx: 8192 }

const prompt = (sym: string, px: string) => `Symbol: ${sym}
Strategy proposal: BUY at ${px} (stop ${(Number(px) * 0.99).toFixed(4)}, target ${(Number(px) * 1.02).toFixed(4)}, strategy score 0.74)
Session: 2026-12-21, minutes to close: 212
Data feed: iex (IEX exchange only; volume understates the whole market)

Indicators:
- close: ${px}
- ema_fast: ${(Number(px) * 0.998).toFixed(4)}
- rsi: 61.2000
- relative_volume: 1.8400

Strategy checks:
- [pass] trend: ema_fast above ema_slow
- [pass] vwap: close above VWAP

Return JSON with symbol "${sym}".`
const analyses = [
  { id: 3, symbol: 'NVDA', model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', valid: true, latency_ms: 3120, prompt_tokens: 742,
    completion_tokens: 96, created_at: new Date(Date.now() - 4 * 60_000).toISOString(), prompt: prompt('NVDA', '141.2300'),
    response_raw: '{"symbol":"NVDA","action":"BUY","confidence":0.74,"reasoning":"Price holds above VWAP with rising fast EMA and 1.8x relative volume. RSI 61 leaves room before overextension.","risk_flags":["IEX volume only"],"suggested_holding_period":"1-2 hours"}',
    recommendation: { symbol: 'NVDA', action: 'BUY', confidence: 0.74, reasoning: 'Price holds above VWAP with rising fast EMA and 1.8x relative volume. RSI 61 leaves room before overextension.', risk_flags: ['IEX volume only'], suggested_holding_period: '1-2 hours' } },
  { id: 2, symbol: 'AMD', model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', valid: true, latency_ms: 2840, prompt_tokens: 731,
    completion_tokens: 88, created_at: new Date(Date.now() - 19 * 60_000).toISOString(), prompt: prompt('AMD', '118.4100'),
    response_raw: '{"symbol":"AMD","action":"HOLD","confidence":0.55,"reasoning":"Momentum is positive but the last two bars show long upper wicks near resistance.","risk_flags":["near resistance","wide ranges"],"suggested_holding_period":"intraday"}',
    recommendation: { symbol: 'AMD', action: 'HOLD', confidence: 0.55, reasoning: 'Momentum is positive but the last two bars show long upper wicks near resistance.', risk_flags: ['near resistance', 'wide ranges'], suggested_holding_period: 'intraday' } },
  { id: 1, symbol: 'PLTR', model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', valid: false, error: 'invalid model output: confidence 1.4 out of range',
    latency_ms: 2210, prompt_tokens: 725, completion_tokens: 71, created_at: new Date(Date.now() - 41 * 60_000).toISOString(), prompt: prompt('PLTR', '24.9000'),
    response_raw: '{"symbol":"PLTR","action":"BUY","confidence":1.4}' },
]
const modelStats = [{ model: 'qwen3.8:27b', prompt_version: 'candidate-review-v1', analyses: 3, valid_rate: 0.67, avg_latency_ms: 2723, avg_confidence: 0.65, buys: 1, sells: 0, holds: 1, no_actions: 0 }]

/** Serves every /api/v1 call from fixtures so the UI can be tested offline. */
export async function mockApi(page: Page, opts: { autoToken?: boolean } = {}) {
  const autoToken = opts.autoToken ?? true
  let activeProfile: ProfileId = 'balanced'
  await mockLiveEvents(page)
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname.replace('/api/v1', '')
    const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
    const applied = /^\/profiles\/(conservative|balanced|aggressive)\/apply$/.exec(p)
    if (applied && route.request().method() === 'POST' && route.request().headers()['authorization'] === 'Bearer test-token') {
      activeProfile = applied[1] as ProfileId
      return json(presetFixture('/profiles', activeProfile))
    }
    if (p === '/portfolios/simulate' && route.request().headers()['authorization'] === 'Bearer test-token') return json(mixSimulation)
    if (route.request().method() === 'POST') return json({ error: 'invalid or missing API token' }, 401)
    const ap = autopilotFixture(p)
    if (ap !== undefined) return json(ap)
    const lab = labFixture(p)
    if (lab !== undefined) return json(lab)
    const preset = presetFixture(p, activeProfile)
    if (preset !== undefined) return json(preset)
    const mctx = marketContextFixture(p)
    if (mctx !== undefined) return json(mctx)
    const live = liveFixture(p)
    if (live !== undefined) return json(live)
    const guards = safeguardsFixture(p)
    if (guards !== undefined) return json(guards)
    if (p === '/reports/monthly') return json(monthlyReports)
    const product = productFixture(p, url)
    if (product !== undefined) return json(product)
    switch (true) {
      case p === '/auth/local-token':
        return autoToken ? json({ token: 'test-token', configured: true })
          : json({ error: 'the API token is only provided to the dashboard on this computer' }, 403)
      case p === '/longterm': return json(longtermView)
      case p === '/daily': return json(dailyView)
      case p === '/portfolios': return json(portfoliosView)
      case p === '/autoinvest': return json(monthlyInvesting)
      case p === '/scoreboard': return json(scoreboard)
      case p === '/rsu': return json(rsuView)
      case p === '/health': return json(health)
      case p === '/setup/status': return json(setupStatus())
      case p === '/simulation': return json(simView)
      case p === '/trades': return json({ trades, fills })
      case p === '/orders': return json({ orders })
      case p === '/risk/events': return json({ events })
      case p === '/portfolio': return json({ snapshots: snapshots(), day_pnl_cents: 190 })
      case p === '/market/status': return json(market)
      case p === '/market/bars': return json({ bars: bars(url.searchParams.get('symbol') ?? 'SPY') })
      case p === '/signals': return json({ signals: [{ id: 1, uid: 'u', strategy_id: 'momentum', symbol: url.searchParams.get('symbol') ?? 'SPY',
        timeframe: '5Min', bar_start: '2026-12-21T15:00:00Z', generated_at: '2026-12-21T15:05:00Z', action: 'ENTER_LONG', score: 0.7,
        price: 100.2, status: 'order_submitted' }] })
      case p === '/backtests': return json(backtestList())
      case p.startsWith('/backtests/'): return json(backtestResult())
      case p === '/scanner': return json({ scan: scanFixture() })
      case p === '/ai/status': return json({ ...ai, installed_models: [...ai.installed_models, { name: 'gemma3:12b', digest: 'y', size: 8e9 }, { name: 'llama3.2:3b', digest: 'z', size: 2e9 }] })
      case p === '/ai/analyses': return json({ analyses })
      case p === '/ai/models/stats': return json({ models: modelStats })
      default: return json({ error: 'not found' }, 404)
    }
  })
}

/** A two-strategy scan: one row per symbol and strategy. */
function scanFixture() {
  const row = (symbol: string, strategy: string, action: string, ind: Record<string, number>, failed: string[]) => ({
    symbol, strategy_id: strategy, new_signal: action !== 'NONE',
    evaluation: { symbol, price: ind.close, action, score: action === 'NONE' ? 0 : 0.71, indicators: ind,
      entry_checks: failed.map((name) => ({ name, passed: false, detail: '' })), exit_checks: [] },
  })
  return {
    ran_at: '2026-12-21T15:05:00Z', live: true, session_date: '2026-12-21', strategy_id: 'momentum', params_hash: '3f9a2c1d7e', timeframe: '5Min',
    strategies: [{ id: 'momentum', params_hash: '3f9a2c1d7e' }, { id: 'orb', params_hash: '51be0a7c22' }],
    symbols: [
      row('SPY', 'momentum', 'NONE', { close: 601.42, rsi: 58.1, relative_volume: 1.1, momentum: 0.0011, vwap: 600.9 }, ['relative_volume', 'momentum']),
      row('SPY', 'orb', 'NONE', { close: 601.42, range_high: 602.1, range_low: 599.8, volume_ratio: 0.9 }, ['breakout', 'volume_confirm']),
      row('NVDA', 'momentum', 'ENTER_LONG', { close: 141.88, rsi: 63.4, relative_volume: 2.6, momentum: 0.0042, vwap: 140.7 }, []),
      row('NVDA', 'orb', 'NONE', { close: 141.88, range_high: 141.2, range_low: 139.9, volume_ratio: 2.1 }, ['first_breakout']),
      row('AAPL', 'momentum', 'NONE', { close: 251.1, rsi: 47.9, relative_volume: 0.8, momentum: -0.0006, vwap: 251.6 }, ['trend', 'above_vwap', 'rsi_band']),
      row('AAPL', 'orb', 'ENTER_LONG', { close: 251.1, range_high: 250.6, range_low: 249.4, volume_ratio: 1.9 }, []),
    ],
  }
}
