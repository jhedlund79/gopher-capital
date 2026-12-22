import { LiveBuyCard } from '@/components/LiveBuyCard'
import { PollView } from '@/components/LoadState'
import { FillsTable, OrdersTable, PositionsTable, TradesTable } from '@/components/sim'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { usePolling } from '@/hooks/usePolling'
import { getOrders, getSimulation, getTrades } from '@/services/api'

const loadTrades = (s: AbortSignal) => getTrades(s, 500)
const loadOrders = (s: AbortSignal) => getOrders(s, 500)

export function TradingPage() {
  const sim = usePolling(getSimulation, 10_000)
  const trades = usePolling(loadTrades, 15_000)
  const orders = usePolling(loadOrders, 15_000)
  const count = (n: number | undefined) =>
    n === undefined ? null : <span className="text-muted-foreground ml-1.5 text-xs tabular-nums">{n}</span>
  return (
    <div className="space-y-6">
    <LiveBuyCard holdings={sim.kind === 'ready' ? (sim.data.valuation?.positions ?? []).filter((p) => p.manual) : []} marketOpen={sim.kind === 'ready' && sim.data.market_open} />
      <Tabs defaultValue="positions" className="gap-4">
      <TabsList>
        <TabsTrigger value="positions">Positions{count(sim.kind === 'ready' ? (sim.data.valuation?.positions.length ?? 0) : undefined)}</TabsTrigger>
        <TabsTrigger value="orders">Orders{count(orders.kind === 'ready' ? orders.data.orders.length : undefined)}</TabsTrigger>
        <TabsTrigger value="trades">Trades{count(trades.kind === 'ready' ? trades.data.trades.length : undefined)}</TabsTrigger>
        <TabsTrigger value="fills">Fills{count(trades.kind === 'ready' ? trades.data.fills.length : undefined)}</TabsTrigger>
      </TabsList>
      <Card>
        <CardContent>
          <TabsContent value="positions">
            <PollView state={sim} what="positions" skeleton="h-32">{(d) => <PositionsTable items={d.valuation?.positions ?? []} />}</PollView>
          </TabsContent>
          <TabsContent value="orders"><PollView state={orders} what="orders" skeleton="h-32">{(d) => <OrdersTable items={d.orders} />}</PollView></TabsContent>
          <TabsContent value="trades"><PollView state={trades} what="trades" skeleton="h-32">{(d) => <TradesTable items={d.trades} />}</PollView></TabsContent>
          <TabsContent value="fills"><PollView state={trades} what="fills" skeleton="h-32">{(d) => <FillsTable items={d.fills} />}</PollView></TabsContent>
        </CardContent>
      </Card>
    </Tabs>
    </div>
  )
}
