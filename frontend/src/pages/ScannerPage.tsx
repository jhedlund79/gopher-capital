import { NewsPanel } from '@/components/NewsPanel'
import { InlineError } from '@/components/LoadState'
import { RegimeCard } from '@/components/RegimeCard'
import { ScannerPanel } from '@/components/ScannerPanel'
import { SymbolChart } from '@/components/SymbolChart'
import { Skeleton } from '@/components/ui/skeleton'
import { useHashParams } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { getMarketStatus, getScreener } from '@/services/api'

export function ScannerPage() {
  const m = usePolling(getMarketStatus, 60_000)
  const scr = usePolling(getScreener, 60_000)
  const symbol = useHashParams().get('symbol') ?? undefined
  return (
    <div className="flex flex-col gap-6">
      {m.kind === 'loading' ? (
        <Skeleton className="h-96 w-full" aria-label="Loading chart" />
      ) : m.kind === 'error' ? (
        <InlineError what="the symbol list" message={m.message} className="py-6" />
      ) : (
        <SymbolChart key={symbol} symbols={m.data.symbols} initial={symbol} />
      )}
      <RegimeCard />
      <ScannerPanel picks={scr.kind === 'ready' ? scr.data.universe.picks : undefined} />
      <NewsPanel initial={symbol} />
    </div>
  )
}
