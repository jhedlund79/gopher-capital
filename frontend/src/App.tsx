import { useEffect } from 'react'

import { AppShell } from '@/components/AppShell'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useHashRoute } from '@/hooks/useHashRoute'
import { LiveEventsProvider } from '@/hooks/useLiveEvents'
import { ActivityPage } from '@/pages/ActivityPage'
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
import { MonthlyInvestingPage } from '@/pages/MonthlyInvestingPage'
import { PortfoliosPage } from '@/pages/PortfoliosPage'
import { RealMoneyPage } from '@/pages/RealMoneyPage'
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
  '/monthly-investing': MonthlyInvestingPage,
  '/daily': DailyPage,
  '/rsu': RsuPage,
  '/autopilot': AutopilotPage,
  '/lab': LabPage,
  '/ai': AIPage,
  '/controls': ControlsPage,
  '/real-money': RealMoneyPage,
  '/performance': PerformancePage,
  '/journal': JournalPage,
  '/reports': ReportsPage,
  '/activity': ActivityPage,
  '/settings': SettingsPage,
}

/** Old addresses that now live elsewhere (bookmarks, old alerts). */
const moved: Record<string, string> = { '/ai-models': '/ai?tab=models' }

export default function App() {
  const route = useHashRoute()
  useEffect(() => {
    if (moved[route]) window.location.replace(`#${moved[route]}`)
  }, [route])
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
