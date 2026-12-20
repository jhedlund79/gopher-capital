import { NewsPanel } from '@/components/NewsPanel'
import { ScannerPanel } from '@/components/ScannerPanel'
import { SymbolChart } from '@/components/SymbolChart'
import { Skeleton } from '@/components/ui/skeleton'
import { useHashParams } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { getMarketStatus } from '@/services/api'

export function ScannerPage() {
  const m = usePolling(getMarketStatus, 60_000)
  const symbol = useHashParams().get('symbol') ?? undefined
  return (
    <div className="flex flex-col gap-6">
      {m.kind === 'ready' ? <SymbolChart key={symbol} symbols={m.data.symbols} initial={symbol} /> : <Skeleton className="h-96 w-full" />}
      <ScannerPanel />
      <NewsPanel initial={symbol} />
    </div>
  )
}
