import { RiskToleranceCard } from '@/components/RiskSwitch'
import { KillSwitchPanel, brokerLabel, useSafeguards } from '@/components/SafeguardsCard'
import { SimControls } from '@/components/SimControls'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { useApiToken } from '@/lib/token'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { PollView } from '@/components/LoadState'
import { usePolling } from '@/hooks/usePolling'
import { usd } from '@/lib/format'
import { getSimulation } from '@/services/api'
import type { SimulationView } from '@/types/api'

function Rows({ rows }: { rows: [string, string][] }) {
  return (
    <dl className="divide-y text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="flex items-center justify-between gap-4 py-2 first:pt-0 last:pb-0">
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="font-medium tabular-nums">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

function Limits({ v }: { v: SimulationView }) {
  const l = v.limits
  return (
    <Rows
      rows={[
        ['Max open positions', String(l.max_open_positions)],
        ['Max total exposure', usd(l.max_exposure_cents)],
        ['Max position value', usd(l.max_position_value_cents)],
        ['Risk per trade (target / cap)', `${usd(l.risk_per_trade_min_cents)} / ${usd(l.risk_per_trade_max_cents)}`],
        ['Daily loss shutdown', usd(l.daily_loss_limit_cents)],
        ['Max entries per day', String(l.max_trades_per_day)],
        ['Fractional shares', l.fractional_shares === false ? 'Off (whole shares only)' : 'On (min order $1)'],
        ['Leverage · shorting · options', 'Disabled'],
      ]}
    />
  )
}

function Execution({ v }: { v: SimulationView }) {
  const x = v.execution
  return (
    <Rows
      rows={[
        ['Market data feed', v.feed.toUpperCase()],
        ['Slippage', `${x.slippage_bps} bps (min ${usd(x.min_slippage_cents)}/share)`],
        ['Commission', usd(x.commission_cents)],
        ['Sell-side fees', `${x.sell_fee_bps} bps`],
        ['Partial fills', x.partial_fills ? 'Limited to displayed size' : 'Off'],
        ['No-quote fallback spread', `${x.fallback_spread_bps} bps (exits only)`],
        ['End-of-day exit', `${x.eod_exit_minutes} min before close`],
      ]}
    />
  )
}

/** The global kill switch, next to the simulation controls. */
function KillSwitchCard() {
  const [view, error, reload] = useSafeguards()
  const [token] = useApiToken()
  return (
    <Card>
      <CardHeader>
        <CardTitle>Kill switch</CardTitle>
        <CardDescription>Blocks every new entry, across restarts, until released. Details and pre-trade checks are in Settings → Safeguards.</CardDescription>
        {view && (
          <CardAction>
            <Badge variant="outline" className="font-mono text-[11px] tracking-wider">{brokerLabel(view.broker).toUpperCase()}</Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent>
        {view ? <KillSwitchPanel view={view} token={token} onChange={reload} /> : error ? <p className="text-sm">{error}</p> : <Skeleton className="h-20 w-full" />}
      </CardContent>
    </Card>
  )
}

export function ControlsPage() {
  const sim = usePolling(getSimulation, 5_000)
  const v = sim.kind === 'ready' ? sim.data : undefined
  return (
    <div className="grid items-start gap-6 lg:grid-cols-2">
      <div className="lg:col-span-2">
        <SimControls view={v} />
      </div>
      <div className="lg:col-span-2">
        <RiskToleranceCard />
        <KillSwitchCard />
      </div>
      <Card>
        <CardHeader>
          <CardTitle>Risk limits</CardTitle>
          <CardDescription>Deterministic; the AI cannot change them. Set by the risk tolerance above or edited in Settings.</CardDescription>
        </CardHeader>
        <CardContent><PollView state={sim} what="risk limits" skeleton="h-40">{(d) => <Limits v={d} />}</PollView></CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Execution model</CardTitle>
          <CardDescription>Conservative fill assumptions. Set with SIM_* in .env.</CardDescription>
        </CardHeader>
        <CardContent><PollView state={sim} what="the execution model" skeleton="h-40">{(d) => <Execution v={d} />}</PollView></CardContent>
      </Card>
    </div>
  )
}
