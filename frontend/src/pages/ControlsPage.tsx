import { ApiTokenField } from '@/components/ApiTokenField'
import { friendlyError, PollView } from '@/components/LoadState'
import { MarketFiltersCard } from '@/components/MarketFiltersCard'
import { CalibrationPanel } from '@/components/OpsCard'
import { PageTabs } from '@/components/PageTabs'
import { RiskToleranceCard } from '@/components/RiskSwitch'
import { KillSwitchPanel, SafeguardsCard, useSafeguards } from '@/components/SafeguardsCard'
import { ProtectionCard, RiskLimitsCard } from '@/components/settings/RiskLimits'
import { useSettingsView } from '@/components/settings/form'
import { SimControls } from '@/components/SimControls'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { usd } from '@/lib/format'
import { useApiToken, type TokenState } from '@/lib/token'
import { getSimulation } from '@/services/api'
import type { SimulationView } from '@/types/api'

function Execution({ v }: { v: SimulationView }) {
  const x = v.execution
  const rows: [string, string][] = [
    ['Market data feed', v.feed.toUpperCase()],
    ['Slippage', `${x.slippage_bps} bps (min ${usd(x.min_slippage_cents)}/share)`],
    ['Commission', usd(x.commission_cents)],
    ['Sell-side fees', `${x.sell_fee_bps} bps`],
    ['Partial fills', x.partial_fills ? 'Limited to displayed size' : 'Off'],
    ['No-quote fallback spread', `${x.fallback_spread_bps} bps (exits only)`],
    ['End-of-day exit', `${x.eod_exit_minutes} min before close`],
    ['Fractional shares', v.limits.fractional_shares === false ? 'Off (whole shares only)' : 'On (min order $1)'],
    ['Leverage · shorting · options', 'Disabled'],
  ]
  return (
    <dl className="grid gap-x-10 text-sm md:grid-cols-2">
      {rows.map(([k, val]) => (
        <div key={k} className="flex items-center justify-between gap-4 border-b py-2">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="text-right font-medium tabular-nums">{val}</dd>
        </div>
      ))}
    </dl>
  )
}

/** The global kill switch, next to the simulation controls. */
function KillSwitchCard({ token }: { token: TokenState }) {
  const [view, error, reload] = useSafeguards()
  return (
    <Card>
      <CardHeader>
        <CardTitle>Kill switch</CardTitle>
        <CardDescription>Blocks every new entry, across restarts, until you release it.</CardDescription>
      </CardHeader>
      <CardContent>
        {view ? <KillSwitchPanel view={view} token={token} onChange={reload} /> : error ? <p className="text-sm">{error}</p> : <Skeleton className="h-20 w-full" />}
      </CardContent>
    </Card>
  )
}

function LimitForms({ token, settings }: { token: TokenState; settings: ReturnType<typeof useSettingsView> }) {
  const { view, setView, error, announce } = settings
  if (error) return <Alert variant="destructive"><AlertTitle>Limits unavailable</AlertTitle><AlertDescription>{friendlyError(error)}</AlertDescription></Alert>
  if (!view) return <Skeleton className="h-64 w-full" />
  return (
    <>
      <RiskLimitsCard view={view} token={token} onSaved={(v) => (setView(v), announce(['risk']))} />
      <ProtectionCard view={view} token={token} onSaved={setView} />
    </>
  )
}

export function ControlsPage() {
  const sim = usePolling(getSimulation, 5_000)
  const settings = useSettingsView()
  const [token, setToken] = useApiToken()
  return (
    <div className="space-y-6">
      <ApiTokenField state={token} onChange={setToken} />
      <PageTabs
        tabs={[
          {
            value: 'controls', label: 'Controls', content: (
              <>
                <div className="grid gap-6 lg:grid-cols-2">
                  <SimControls view={sim.kind === 'ready' ? sim.data : undefined} auth={token} />
                  <KillSwitchCard token={token} />
                </div>
                <RiskToleranceCard />
              </>
            ),
          },
          { value: 'limits', label: 'Limits', keep: true, content: <LimitForms token={token} settings={settings} /> },
          { value: 'filters', label: 'Market filters', keep: true, content: <MarketFiltersCard token={token} /> },
          { value: 'safeguards', label: 'Safeguards', keep: true, content: <SafeguardsCard token={token} /> },
          {
            value: 'costs', label: 'Costs & fills', content: (
              <Card>
                <CardHeader>
                  <CardTitle>Execution model</CardTitle>
                  <CardDescription>Conservative fill assumptions, used by the simulation and by backtests. Set with SIM_* in .env.</CardDescription>
                </CardHeader>
                <CardContent className="space-y-6">
                  <PollView state={sim} what="the execution model" skeleton="h-40">{(d) => <Execution v={d} />}</PollView>
                  <CalibrationPanel />
                </CardContent>
              </Card>
            ),
          },
        ]}
      />
    </div>
  )
}
