import { FillsTable, OrdersTable, PositionsTable, TradesTable } from '@/components/sim'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { usePolling } from '@/hooks/usePolling'
import { getOrders, getSimulation, getTrades } from '@/services/api'

const loadTrades = (s: AbortSignal) => getTrades(s, 500)
const loadOrders = (s: AbortSignal) => getOrders(s, 500)

export function TradingPage() {
  const sim = usePolling(getSimulation, 10_000)
  const trades = usePolling(loadTrades, 15_000)
  const orders = usePolling(loadOrders, 15_000)
  const wait = <Skeleton className="h-32 w-full" />
  const count = (n: number | undefined) =>
    n === undefined ? null : <span className="text-muted-foreground ml-1.5 text-xs tabular-nums">{n}</span>
  return (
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
            {sim.kind === 'ready' ? <PositionsTable items={sim.data.valuation?.positions ?? []} /> : wait}
          </TabsContent>
          <TabsContent value="orders">{orders.kind === 'ready' ? <OrdersTable items={orders.data.orders} /> : wait}</TabsContent>
          <TabsContent value="trades">{trades.kind === 'ready' ? <TradesTable items={trades.data.trades} /> : wait}</TabsContent>
          <TabsContent value="fills">{trades.kind === 'ready' ? <FillsTable items={trades.data.fills} /> : wait}</TabsContent>
        </CardContent>
      </Card>
    </Tabs>
  )
}
