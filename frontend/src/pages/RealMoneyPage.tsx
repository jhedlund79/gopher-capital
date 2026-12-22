import { CircleX } from 'lucide-react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { friendlyError } from '@/components/LoadState'
import { LiveReadinessCard } from '@/components/LiveReadinessCard'
import { LiveTradingCard } from '@/components/LiveTradingCard'
import { ProfitCheckCard } from '@/components/ProfitCheckCard'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { usePolling } from '@/hooks/usePolling'
import { useApiToken } from '@/lib/token'
import { getSettings } from '@/services/api'

const loadSettings = () => getSettings()

/** Everything about the locked live broker in one place (D-057, D-074):
 * its state and limits first, then what still has to be met to arm it. */
export function RealMoneyPage() {
  const [token, setToken] = useApiToken()
  const settings = usePolling(loadSettings, 60_000)
  return (
    <div className="space-y-6">
      <ApiTokenField state={token} onChange={setToken} />
      <LiveTradingCard token={token} />
      {settings.kind === 'ready' && (
        <LiveReadinessCard tradingMode={settings.data.trading_mode} liveEnabled={settings.data.live_trading_enabled} />
      )}
      {settings.kind === 'error' && (
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>What is still needed to arm could not be loaded</AlertTitle>
          <AlertDescription>{friendlyError(settings.message)}</AlertDescription>
        </Alert>
      )}
      <ProfitCheckCard />
    </div>
  )
}
