import { AppShell } from '@/components/AppShell'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useHashRoute } from '@/hooks/useHashRoute'
import { LiveEventsProvider } from '@/hooks/useLiveEvents'
import { ActivityPage } from '@/pages/ActivityPage'
import { AIModelsPage } from '@/pages/AIModelsPage'
import { AIPage } from '@/pages/AIPage'
import { AutopilotPage } from '@/pages/AutopilotPage'
import { BacktestPage } from '@/pages/BacktestPage'
import { ControlsPage } from '@/pages/ControlsPage'
import { DailyPage } from '@/pages/DailyPage'
import { JournalPage } from '@/pages/JournalPage'
import { LabPage } from '@/pages/LabPage'
import { LongTermPage } from '@/pages/LongTermPage'
import { OverviewPage } from '@/pages/OverviewPage'
import { PerformancePage } from '@/pages/PerformancePage'
import { PortfoliosPage } from '@/pages/PortfoliosPage'
import { ReportsPage } from '@/pages/ReportsPage'
import { RsuPage } from '@/pages/RsuPage'
import { ScannerPage } from '@/pages/ScannerPage'
import { SettingsPage } from '@/pages/SettingsPage'
import { TradingPage } from '@/pages/TradingPage'

const pages: Record<string, () => React.JSX.Element> = {
  '/': OverviewPage,
  '/trading': TradingPage,
  '/scanner': ScannerPage,
  '/backtest': BacktestPage,
  '/longterm': LongTermPage,
  '/portfolios': PortfoliosPage,
  '/daily': DailyPage,
  '/rsu': RsuPage,
  '/autopilot': AutopilotPage,
  '/lab': LabPage,
  '/ai': AIPage,
  '/ai-models': AIModelsPage,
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
    <LiveEventsProvider>
      <TooltipProvider delayDuration={300}>
        <AppShell route={pages[route] ? route : '/'}>
          <Page />
        </AppShell>
      </TooltipProvider>
    </LiveEventsProvider>
  )
}
