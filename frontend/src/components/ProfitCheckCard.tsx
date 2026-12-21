import { CircleCheck, CircleDashed, Info } from 'lucide-react'

import { friendlyError } from '@/components/LoadState'
import { Empty, Kpi, Pnl } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { usd } from '@/lib/format'
import { getProfitCheck } from '@/services/api'
import type { ProfitCheckItem } from '@/types/api'

function ItemIcon({ status }: { status: ProfitCheckItem['status'] }) {
  if (status === 'met') return <CircleCheck className="text-foreground mt-0.5 size-4 shrink-0" aria-label="met" />
  if (status === 'info') return <Info className="text-muted-foreground mt-0.5 size-4 shrink-0" aria-label="information" />
  return <CircleDashed className="text-muted-foreground mt-0.5 size-4 shrink-0" aria-label="not met" />
}

/** Whether the latest long run justifies real money (D-061). Required
 * by the live-readiness checklist; it never arms anything. */
export function ProfitCheckCard() {
  const check = usePolling(getProfitCheck, 60_000)
  const c = check.kind === 'ready' ? check.data : null
  return (
    <Card data-testid="profit-check">
      <CardHeader>
        <CardTitle>Profit check</CardTitle>
        <CardDescription>
          {c ? c.summary : 'Did the latest run of 30 days or more make money after every cost, and more than holding SPY?'} Real money cannot be armed until this passes.
        </CardDescription>
        {c && (
          <CardAction>
            <Badge variant={c.passed ? 'default' : 'outline'}>{c.passed ? 'Passed' : c.interim ? 'Run not finished' : 'Not passed'}</Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {check.kind === 'loading' && <Skeleton className="h-40 w-full" />}
        {check.kind === 'error' && <Empty>{friendlyError(check.message)}</Empty>}
        {c && (
          <>
            <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
              <Kpi label="Trading result" value={<Pnl cents={c.net_pnl_cents} />} sub="after spread and fees" />
              <Kpi label="Market data" value={usd(-c.data_cost_cents)} sub={`needs ${c.break_even_monthly_pct.toFixed(1)}% a month to cover`} />
              <Kpi label="After all costs" value={<Pnl cents={c.net_after_costs_cents} />} sub={`${c.trades} trades · ${c.days} days`} />
              <Kpi label={`Holding ${c.benchmark}`} value={c.benchmark_pnl_cents === undefined ? '—' : <Pnl cents={c.benchmark_pnl_cents} />} sub="same money, same days" />
            </div>
            <ul className="divide-y rounded-lg border">
              {c.items.map((it) => (
                <li key={it.id} className="flex gap-3 px-4 py-3" data-status={it.status}>
                  <ItemIcon status={it.status} />
                  <div className="min-w-0 space-y-0.5">
                    <p className="text-sm font-medium">{it.title}</p>
                    <p className="text-muted-foreground text-xs">{it.detail}</p>
                  </div>
                </li>
              ))}
            </ul>
          </>
        )}
      </CardContent>
    </Card>
  )
}
