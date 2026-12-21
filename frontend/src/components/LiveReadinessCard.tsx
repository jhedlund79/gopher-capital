import { CircleCheck, CircleDashed, Info, Lock } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { getReadiness } from '@/services/safeguards'
import type { Readiness, ReadinessItem } from '@/types/safeguards'

function ItemIcon({ status }: { status: ReadinessItem['status'] }) {
  if (status === 'met') return <CircleCheck className="text-foreground mt-0.5 size-4 shrink-0" aria-label="met" />
  if (status === 'info') return <Info className="text-muted-foreground mt-0.5 size-4 shrink-0" aria-label="information" />
  return <CircleDashed className="text-muted-foreground mt-0.5 size-4 shrink-0" aria-label="not met" />
}

/** Settings: what must be met before Jason can arm live trading (D-057).
 * Meeting every item arms nothing by itself. */
export function LiveReadinessCard({ tradingMode, liveEnabled }: { tradingMode: string; liveEnabled: boolean }) {
  const [r, setR] = useState<Readiness | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const load = () => getReadiness().then(setR, (e: unknown) => setError(e instanceof Error ? e.message : String(e)))
    load()
    const t = setInterval(load, 60_000)
    return () => clearInterval(t)
  }, [])
  return (
    <Card data-testid="live-readiness">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Lock className="size-4" /> Live trading readiness</CardTitle>
        <CardDescription>
          Mode <span className="font-mono">{tradingMode}</span>. Live trading is {liveEnabled ? 'enabled in .env' : 'off'}; it can only be switched on in .env,
          never by the dashboard, the AI, the autopilot or a restart. Arming real-money entries needs every requirement below met.
        </CardDescription>
        <CardAction>
          <Badge variant="outline" className="gap-1.5 font-mono text-[11px] tracking-wider"><Lock className="size-3" /> {r?.live_trading_allowed ? 'CAN ARM' : 'LIVE LOCKED'}</Badge>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {error && !r && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {!r && !error && <Skeleton className="h-64 w-full" />}
        {r && (
          <>
            <div className="space-y-2">
              <div className="flex items-baseline justify-between gap-4 text-sm">
                <span className="font-medium tabular-nums">
                  {r.met} of {r.total} requirements met
                </span>
                <span className="text-muted-foreground text-xs">All needed to arm</span>
              </div>
              <Progress value={r.total ? (r.met / r.total) * 100 : 0} aria-label="requirements met" />
              <p className="text-muted-foreground text-xs">{r.summary}</p>
            </div>
            <ul className="divide-y rounded-lg border">
              {r.items.map((it) => (
                <li key={it.id} className="flex gap-3 px-4 py-3" data-status={it.status}>
                  <ItemIcon status={it.status} />
                  <div className="min-w-0 space-y-0.5">
                    <p className={`text-sm font-medium ${it.status === 'not_met' ? 'text-muted-foreground' : ''}`}>{it.title}</p>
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
