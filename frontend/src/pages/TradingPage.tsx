import { LiveBuyCard } from '@/components/LiveBuyCard'
import { PollView } from '@/components/LoadState'
import { PageTabs } from '@/components/PageTabs'
import { FillsTable, OrdersTable, PositionsTable } from '@/components/sim'
import { Card, CardContent } from '@/components/ui/card'
import { usePolling } from '@/hooks/usePolling'
import { getOrders, getSimulation, getTrades } from '@/services/api'

const loadTrades = (s: AbortSignal) => getTrades(s, 500)
const loadOrders = (s: AbortSignal) => getOrders(s, 500)

export function TradingPage() {
  const sim = usePolling(getSimulation, 10_000)
  const trades = usePolling(loadTrades, 15_000)
  const orders = usePolling(loadOrders, 15_000)
  const positions = sim.kind === 'ready' ? (sim.data.valuation?.positions ?? []) : []
  const card = (body: React.ReactNode) => <Card><CardContent>{body}</CardContent></Card>
  return (
    <div className="space-y-6">
      <PageTabs
        tabs={[
          {
            value: 'positions', label: 'Positions', count: sim.kind === 'ready' ? positions.length : undefined,
            content: card(<PollView state={sim} what="positions" skeleton="h-32">{() => <PositionsTable items={positions} />}</PollView>),
          },
          {
            value: 'orders', label: 'Orders', count: orders.kind === 'ready' ? orders.data.orders.length : undefined,
            content: card(<PollView state={orders} what="orders" skeleton="h-32">{(d) => <OrdersTable items={d.orders} />}</PollView>),
          },
          {
            value: 'fills', label: 'Fills', count: trades.kind === 'ready' ? trades.data.fills.length : undefined,
            content: card(<PollView state={trades} what="fills" skeleton="h-32">{(d) => <FillsTable items={d.fills} />}</PollView>),
          },
        ]}
      />
      <p className="text-muted-foreground text-sm">
        Closed trades are explained one by one in the <a className="text-foreground font-medium underline underline-offset-4" href="#/journal">Trade journal</a>.
      </p>
      <LiveBuyCard holdings={positions.filter((p) => p.manual)} marketOpen={sim.kind === 'ready' && sim.data.market_open} />
    </div>
  )
}
