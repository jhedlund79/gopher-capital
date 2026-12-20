import { AIPanel } from '@/components/AIPanel'
import { HealthPanel } from '@/components/HealthPanel'
import { MarketPanel } from '@/components/MarketPanel'
import { ScannerPanel } from '@/components/ScannerPanel'
import { Badge } from '@/components/ui/badge'

export default function App() {
  return (
    <div className="min-h-screen">
      <header className="border-b">
        <div className="mx-auto flex max-w-6xl items-center justify-between px-6 py-4">
          <h1 className="text-lg font-semibold tracking-tight">MicroTrader AI</h1>
          <Badge variant="outline" className="uppercase tracking-wide">
            Simulation only · no real money
          </Badge>
        </div>
      </header>
      <main className="mx-auto grid max-w-6xl items-start gap-6 px-6 py-8 md:grid-cols-2">
        <HealthPanel />
        <MarketPanel />
        <ScannerPanel />
        <AIPanel />
      </main>
    </div>
  )
}
