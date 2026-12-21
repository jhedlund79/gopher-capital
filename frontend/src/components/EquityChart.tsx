import { EquityCurve } from '@/components/EquityCurve'
import { friendlyError } from '@/components/LoadState'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { getPortfolio } from '@/services/api'

export function EquityChart({ pollMs = 30_000 }: { pollMs?: number }) {
  const p = usePolling(getPortfolio, pollMs)
  return (
    <Card className="md:col-span-2">
      <CardHeader>
        <CardTitle>Equity</CardTitle>
        <CardDescription>Account value from portfolio snapshots (every 5 minutes and after each fill).</CardDescription>
      </CardHeader>
      <CardContent>
        {p.kind === 'loading' && <Skeleton className="h-[220px] w-full" />}
        {p.kind === 'error' && <p className="text-muted-foreground text-sm">{friendlyError(p.message)}</p>}
        {p.kind === 'ready' &&
          (p.data.snapshots.length < 2 ? (
            <p className="text-muted-foreground text-sm">Not enough snapshots yet. The curve appears once the simulation has run a little.</p>
          ) : (
            <EquityCurve points={p.data.snapshots.map((s) => ({ time: s.taken_at, cents: s.equity_cents }))} />
          ))}
      </CardContent>
    </Card>
  )
}
