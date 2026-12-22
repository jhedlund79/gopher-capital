import { CircleCheck, CircleAlert, Database, ShieldOff } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { getHealth } from '@/services/api'

export function HealthPanel({ pollMs = 10_000 }: { pollMs?: number }) {
  const state = usePolling(getHealth, pollMs)

  return (
    <Card>
      <CardHeader>
        <CardTitle>System</CardTitle>
        <CardDescription>Backend, database and trading mode</CardDescription>
        {state.kind === 'ready' && (
          <CardAction>
            {state.data.status === 'ok' ? (
              <Badge variant="success">
                <CircleCheck /> Healthy
              </Badge>
            ) : (
              <Badge variant="danger">
                <CircleAlert /> Degraded
              </Badge>
            )}
          </CardAction>
        )}
      </CardHeader>
      <CardContent>
        {state.kind === 'loading' && <Skeleton className="h-24 w-full" />}
        {state.kind === 'error' && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>Backend unreachable</AlertTitle>
            <AlertDescription>{friendlyError(state.message)}</AlertDescription>
          </Alert>
        )}
        {state.kind === 'ready' && (
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
            <dt className="text-muted-foreground flex items-center gap-2">
              <Database className="size-4" /> Database
            </dt>
            <dd>{state.data.database === 'ok' ? `Connected (schema v${state.data.schema_version})` : 'Error'}</dd>
            <dt className="text-muted-foreground">Trading mode</dt>
            <dd className="capitalize">{state.data.trading_mode}</dd>
            <dt className="text-muted-foreground flex items-center gap-2">
              <ShieldOff className="size-4" /> Live trading
            </dt>
            <dd className={state.data.live_trading_enabled ? 'font-semibold' : ''}>
              {state.data.live_trading_enabled ? 'ENABLED' : 'Disabled'}
            </dd>
            <dt className="text-muted-foreground">Version</dt>
            <dd className="font-mono text-xs leading-5">{state.data.version}</dd>
          </dl>
        )}
      </CardContent>
    </Card>
  )
}
