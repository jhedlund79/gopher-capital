import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { rowsFromGroups } from '@/lib/strategies'
import { StrategyResultsTable } from './StrategyResults'

describe('StrategyResultsTable', () => {
  it('lists each strategy with trades, win rate, share and P&L', () => {
    render(
      <StrategyResultsTable
        rows={rowsFromGroups([
          { key: 'orb', trades: 4, wins: 3, win_rate: 0.75, net_pnl_cents: 3000 },
          { key: 'momentum', trades: 2, wins: 0, win_rate: 0, net_pnl_cents: -1000 },
        ])}
      />,
    )
    const table = screen.getByRole('table', { name: 'Results by strategy' })
    const rows = within(table).getAllByRole('row')
    expect(rows).toHaveLength(3)
    expect(within(rows[1]).getByText('Opening-range breakout')).toBeInTheDocument()
    expect(within(rows[1]).getByText('+$30.00')).toBeInTheDocument()
    expect(within(rows[2]).getByText('Intraday momentum')).toBeInTheDocument()
    expect(within(rows[2]).getByText('−$10.00')).toBeInTheDocument()
    expect(within(rows[1]).getByText('75%', { selector: 'td' })).toBeInTheDocument()
  })

  it('shows signal columns for the final report and an empty state', () => {
    const { rerender } = render(
      <StrategyResultsTable signals rows={[{ strategy: 'orb', trades: 1, wins: 1, win_rate: 1, net_pnl_cents: 500, entry_signals: 7, executed: 1 }]} />,
    )
    expect(screen.getByText('Entry signals')).toBeInTheDocument()
    expect(screen.getByText('7')).toBeInTheDocument()
    rerender(<StrategyResultsTable rows={[]} />)
    expect(screen.getByText('No closed trades yet.')).toBeInTheDocument()
  })
})
