import { describe, expect, it } from 'vitest'

import { strategyLabel, strategyName } from './strategies'

describe('strategy labels', () => {
  it('names known strategies and combinations', () => {
    expect(strategyLabel('orb')).toBe('ORB')
    expect(strategyLabel('momentum+orb')).toBe('Momentum + ORB')
    expect(strategyName('orb')).toBe('Opening-range breakout')
    expect(strategyLabel('custom')).toBe('custom')
    expect(strategyLabel('')).toBe('—')
    expect(strategyLabel(undefined)).toBe('—')
  })
})
