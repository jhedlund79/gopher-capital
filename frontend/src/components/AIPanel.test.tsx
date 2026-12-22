import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { AIReviews, AIStatusStrip } from './AIPanel'

const status = {
  mode: 'gate', model: 'qwen3.6:27b', provider: 'ollama', min_confidence: 0.6, reachable: true, model_installed: true,
  installed_models: [{ name: 'qwen3.6:27b' }], prompt_version: 'candidate-review-v1', num_ctx: 8192,
}
const analyses = [
  { id: 2, symbol: 'MSFT', model: 'qwen3.6:27b', prompt_version: 'v1', valid: false, error: 'invalid model output: bad json', latency_ms: 800, created_at: '2026-12-18T16:00:00Z' },
  { id: 1, symbol: 'AAPL', model: 'qwen3.6:27b', prompt_version: 'v1', valid: true, latency_ms: 2400, created_at: '2026-12-18T15:59:00Z',
    prompt: 'Symbol: AAPL\nStrategy proposal: BUY at 190.1200 (stop 189.0000, target 192.5000, strategy score 0.81)\n', response_raw: '{"action":"BUY"}', prompt_tokens: 812, completion_tokens: 64,
    recommendation: { symbol: 'AAPL', action: 'BUY', confidence: 0.78, reasoning: 'Strong trend.', risk_flags: ['near resistance'], suggested_holding_period: 'intraday' } },
]

afterEach(() => vi.unstubAllGlobals())

describe('Local AI', () => {
  it('shows mode, model health and the recorded analyses', async () => {
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      const body = url.includes('/ai/status') ? status : { analyses }
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }))
    }))
    render(<><AIStatusStrip /><AIReviews /></>)
    expect(await screen.findByText('Entries also need an AI BUY at 60% confidence or more')).toBeInTheDocument()
    expect(screen.getByText('Model installed')).toBeInTheDocument()
    expect(await screen.findByText('BUY 0.78')).toBeInTheDocument()
    expect(screen.getByText('Strategy proposed BUY at 190.1200')).toBeInTheDocument()
    expect(screen.getByText('BUY 0.78 meets 0.60, so the entry may go ahead')).toBeInTheDocument()
    expect(screen.getByText('Rejected: invalid model output: bad json')).toBeInTheDocument()
    expect(screen.getByText('No valid AI answer, so the entry is blocked (fail safe)')).toBeInTheDocument()
    fireEvent.click(screen.getByText('Reasoning'))
    expect(await screen.findByText('Strong trend.')).toBeInTheDocument()
    expect(screen.getByText('near resistance')).toBeInTheDocument()
    expect(screen.getByText('11%')).toBeInTheDocument()
  })
})
