import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { events, orders, simView, trades } from '@/test/fixtures'
import type { Order, RiskEvent, SimulationView, Trade } from '@/types/api'

import { KpiStrip, OrdersTable, PositionsTable, RiskEventsList, TradesTable } from './sim'

const v = simView as unknown as SimulationView // fixture literals widen enums

describe('trading components', () => {
  it('shows KPIs with signed P&L', () => {
    render(<KpiStrip v={v} />)
    expect(screen.getByText('$1,001.90')).toBeInTheDocument()
    expect(screen.getByText('+0.19%')).toBeInTheDocument()
    expect(screen.getByText('1 / 2')).toBeInTheDocument()
    expect(screen.getByText('2 / 3')).toBeInTheDocument()
  })

  it('leaves stocks bought by hand out of the strategy limits', () => {
    const [p] = v.valuation!.positions
    render(<KpiStrip v={{ ...v, valuation: { ...v.valuation!, positions: [p, { ...p, symbol: 'KO', manual: true }] } }} />)
    expect(screen.getByText('1 / 2')).toBeInTheDocument()
    expect(screen.getByText(/1 by hand/)).toBeInTheDocument()
  })

  it('renders positions, trades, orders and risk events', () => {
    render(<PositionsTable items={v.valuation!.positions} />)
    expect(screen.getByText('AAPL')).toBeInTheDocument()
    expect(screen.getByText('$100.05')).toBeInTheDocument() // average cost
    render(<TradesTable items={trades as Trade[]} />)
    expect(screen.getByText('End of day')).toBeInTheDocument()
    expect(screen.getByText('−$1.52')).toBeInTheDocument()
    render(<OrdersTable items={orders as Order[]} />)
    expect(screen.getByText('insufficient buying power')).toBeInTheDocument()
    render(<RiskEventsList items={events as RiskEvent[]} />)
    expect(screen.getByText('ai_gate: AI recommends HOLD (0.55)')).toBeInTheDocument()
  })

  it('shows empty states', () => {
    render(<TradesTable items={[]} />)
    expect(screen.getByText('No closed trades yet.')).toBeInTheDocument()
  })
})
