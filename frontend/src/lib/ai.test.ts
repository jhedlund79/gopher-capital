import { describe, expect, it } from 'vitest'

import { gateVerdict, proposalOf } from './ai'
import type { Analysis } from '@/types/api'

const base: Analysis = { id: 1, symbol: 'AAPL', model: 'm', prompt_version: 'v1', valid: true, latency_ms: 1, created_at: '2026-12-18T15:59:00Z',
  recommendation: { symbol: 'AAPL', action: 'BUY', confidence: 0.7, reasoning: '', risk_flags: [], suggested_holding_period: '' } }

describe('gateVerdict', () => {
  it('lets the strategy decide outside gate mode', () => {
    expect(gateVerdict({ ...base, valid: false }, 'advisory', 0.6).allowed).toBe(true)
  })
  it('mirrors the backend gate', () => {
    expect(gateVerdict(base, 'gate', 0.6).allowed).toBe(true)
    expect(gateVerdict(base, 'gate', 0.8).allowed).toBe(false)
    expect(gateVerdict({ ...base, valid: false }, 'gate', 0.6).allowed).toBe(false)
    const hold = { ...base, recommendation: { ...base.recommendation!, action: 'HOLD' as const } }
    expect(gateVerdict(hold, 'gate', 0.1).reason).toContain('HOLD')
  })
})

describe('proposalOf', () => {
  it('reads the strategy proposal from the prompt', () => {
    expect(proposalOf('Symbol: X\nStrategy proposal: BUY at 1.0000 (stop 0.9)\n')).toBe('BUY at 1.0000 (stop 0.9)')
    expect(proposalOf(undefined)).toBeUndefined()
  })
})
