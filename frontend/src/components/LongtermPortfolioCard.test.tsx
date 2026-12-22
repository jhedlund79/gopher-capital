import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { LongtermPortfolioCard } from '@/components/LongtermPortfolioCard'
import type { LongtermPortfolio } from '@/types/longterm'

vi.mock('@/components/CompareChart', () => ({ CompareChart: () => <div data-testid="compare-chart" /> }))

const base: LongtermPortfolio = {
  active: true, started_at: '2026-12-21T22:00:00Z', capital_cents: 100000, benchmark: 'SPY', cash_cents: 100000, positions: [], points: [], trades: [],
  pending: { signal_date: '2026-12-21', generated_at: '2026-12-21T22:01:00Z', picks: ['PANW', 'TGT'], slots: 10, news_errors: 0 },
  stats: { value_cents: 100000, return: 0, benchmark_value_cents: 100000, benchmark_return: 0, max_drawdown: 0, benchmark_max_drawdown: 0, trading_days: 0, costs_cents: 0 },
}

describe('LongtermPortfolioCard', () => {
  it('starts with the chosen amount and rejects a bad one', () => {
    const onStart = vi.fn()
    render(<LongtermPortfolioCard p={null} busy={false} onStart={onStart} onStop={vi.fn()} />)
    fireEvent.change(screen.getByLabelText('Virtual money ($)'), { target: { value: '5' } })
    expect(screen.getByRole('button', { name: 'Start paper portfolio' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Virtual money ($)'), { target: { value: '2500' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start paper portfolio' }))
    expect(onStart).toHaveBeenCalledWith(250000, false)
  })
  it('shows picks waiting for the next close', () => {
    render(<LongtermPortfolioCard p={base} busy={false} onStart={vi.fn()} onStop={vi.fn()} />)
    expect(screen.getByTestId('lt-pending')).toHaveTextContent('PANW, TGT')
  })
  it('asks before replacing a stopped portfolio', () => {
    const onStart = vi.fn()
    render(<LongtermPortfolioCard p={{ ...base, active: false, pending: undefined }} busy={false} onStart={onStart} onStop={vi.fn()} />)
    fireEvent.click(screen.getByRole('button', { name: 'Start a new one' }))
    expect(onStart).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Replace it' }))
    expect(onStart).toHaveBeenCalledWith(100000, true)
  })
})
