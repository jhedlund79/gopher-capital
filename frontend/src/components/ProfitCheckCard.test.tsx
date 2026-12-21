import '@testing-library/jest-dom/vitest'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ProfitCheckCard } from '@/components/ProfitCheckCard'

const body = {
  session_id: 'sim_1', interim: true, passed: false, summary: 'Not proven yet: the run has to finish first.', days: 3, trades: 9,
  starting_capital_cents: 100000, net_pnl_cents: 500, data_cost_cents: 976, net_after_costs_cents: -476, benchmark: 'SPY', break_even_monthly_pct: 9.9,
  items: [{ id: 'finished', title: 'A finished run of at least 30 days', status: 'not_met', detail: 'Interim numbers.' }],
}
afterEach(() => vi.unstubAllGlobals())

describe('ProfitCheckCard', () => {
  it('shows costs and unmet items, and copes with a missing benchmark', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body))))
    render(<ProfitCheckCard />)
    expect(await screen.findByText('Run not finished')).toBeInTheDocument()
    expect(screen.getByText('needs 9.9% a month to cover')).toBeInTheDocument()
    expect(screen.getByLabelText('not met')).toBeInTheDocument()
    expect(screen.getByText('—')).toBeInTheDocument()
  })
})
