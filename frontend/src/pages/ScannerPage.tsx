import { ScannerPanel } from '@/components/ScannerPanel'
import { SymbolChart } from '@/components/SymbolChart'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { getMarketStatus } from '@/services/api'

export function ScannerPage() {
  const m = usePolling(getMarketStatus, 60_000)
  return (
    <div className="flex flex-col gap-6">
      {m.kind === 'ready' ? <SymbolChart symbols={m.data.symbols} /> : <Skeleton className="h-96 w-full" />}
      <ScannerPanel />
    </div>
  )
}
