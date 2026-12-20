import { AppShell } from '@/components/AppShell'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useHashRoute } from '@/hooks/useHashRoute'
import { ActivityPage } from '@/pages/ActivityPage'
import { AIPage } from '@/pages/AIPage'
import { BacktestPage } from '@/pages/BacktestPage'
import { ControlsPage } from '@/pages/ControlsPage'
import { JournalPage } from '@/pages/JournalPage'
import { OverviewPage } from '@/pages/OverviewPage'
import { PerformancePage } from '@/pages/PerformancePage'
import { ReportsPage } from '@/pages/ReportsPage'
import { ScannerPage } from '@/pages/ScannerPage'
import { SettingsPage } from '@/pages/SettingsPage'
import { TradingPage } from '@/pages/TradingPage'

const pages: Record<string, () => React.JSX.Element> = {
  '/': OverviewPage,
  '/trading': TradingPage,
  '/scanner': ScannerPage,
  '/backtest': BacktestPage,
  '/ai': AIPage,
  '/controls': ControlsPage,
  '/performance': PerformancePage,
  '/journal': JournalPage,
  '/reports': ReportsPage,
  '/activity': ActivityPage,
  '/settings': SettingsPage,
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
