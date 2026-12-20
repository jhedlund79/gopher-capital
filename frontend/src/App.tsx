import { AppShell } from '@/components/AppShell'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useHashRoute } from '@/hooks/useHashRoute'
import { AIPage } from '@/pages/AIPage'
import { BacktestPage } from '@/pages/BacktestPage'
import { ControlsPage } from '@/pages/ControlsPage'
import { OverviewPage } from '@/pages/OverviewPage'
import { ScannerPage } from '@/pages/ScannerPage'
import { TradingPage } from '@/pages/TradingPage'

const pages: Record<string, () => React.JSX.Element> = {
  '/': OverviewPage,
  '/trading': TradingPage,
  '/scanner': ScannerPage,
  '/backtest': BacktestPage,
  '/ai': AIPage,
  '/controls': ControlsPage,
}

export default function App() {
  const route = useHashRoute()
  const Page = pages[route] ?? OverviewPage
  return (
    <TooltipProvider delayDuration={300}>
      <AppShell route={pages[route] ? route : '/'}>
        <Page />
      </AppShell>
    </TooltipProvider>
  )
}
