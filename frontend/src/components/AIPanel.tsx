import { Bot, CircleAlert, CircleCheck, CircleX } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { PollView, friendlyError } from '@/components/LoadState'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { ago } from '@/lib/format'
import { getAIStatus, getAnalyses, getModelStats } from '@/services/api'
import type { AIStatus, Analysis, ModelStats } from '@/types/api'

const modeText: Record<AIStatus['mode'], string> = {
  off: 'Off: strategy decides alone',
  advisory: 'Advisory: opinions recorded, never decide',
  gate: 'Gate: entries also need an AI BUY',
}

function StatusDetails({ s }: { s: AIStatus }) {
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
      <dt className="text-muted-foreground">Mode</dt>
      <dd>{modeText[s.mode]}</dd>
      <dt className="text-muted-foreground">Model</dt>
      <dd className="font-mono text-xs leading-5">{s.model || '—'}</dd>
      {s.mode === 'gate' && (
        <>
          <dt className="text-muted-foreground">Min confidence</dt>
          <dd>{s.min_confidence.toFixed(2)}</dd>
        </>
      )}
      {s.mode !== 'off' && (
        <>
          <dt className="text-muted-foreground">Ollama</dt>
          <dd className="flex items-center gap-2">
            {s.reachable ? <CircleCheck className="size-4" /> : <CircleX className="size-4" />}
            {s.reachable ? (s.model_installed ? 'Reachable, model installed' : 'Reachable, model NOT installed') : 'Unreachable'}
          </dd>
        </>
      )}
      <dt className="text-muted-foreground">Prompt</dt>
      <dd className="font-mono text-xs leading-5">{s.prompt_version}</dd>
    </dl>
  )
}

function AnalysisList({ items }: { items: Analysis[] }) {
  if (items.length === 0) return <p className="text-muted-foreground text-sm">No analyses yet. They run for each new entry signal.</p>
  return (
    <ul className="divide-y text-sm">
      {items.map((a) => (
        <li key={a.id} className="space-y-1 py-2">
          <div className="flex items-center justify-between gap-3">
            <span className="flex items-center gap-2">
              <span className="font-mono font-medium">{a.symbol}</span>
              {a.valid && a.recommendation ? (
                <Badge variant={a.recommendation.action === 'BUY' ? 'default' : 'outline'}>
                  {a.recommendation.action} {a.recommendation.confidence.toFixed(2)}
                </Badge>
              ) : (
                <Badge variant="outline">
                  <CircleX /> Invalid
                </Badge>
              )}
            </span>
            <span className="text-muted-foreground text-xs">
              {(a.latency_ms / 1000).toFixed(1)}s · {ago(a.created_at)}
            </span>
          </div>
          <p className="text-muted-foreground text-xs">{a.valid ? a.recommendation?.reasoning : a.error}</p>
          {a.recommendation && a.recommendation.risk_flags.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {a.recommendation.risk_flags.map((f) => (
                <Badge key={f} variant="secondary">
                  {f}
                </Badge>
              ))}
            </div>
          )}
        </li>
      ))}
    </ul>
  )
}

function StatsTable({ rows }: { rows: ModelStats[] }) {
  if (rows.length === 0) return null
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Model</TableHead>
          <TableHead className="text-right">Calls</TableHead>
          <TableHead className="text-right">Valid</TableHead>
          <TableHead className="text-right">Avg latency</TableHead>
          <TableHead className="text-right">Avg conf.</TableHead>
          <TableHead className="text-right">BUY / HOLD / SELL / none</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((m) => (
          <TableRow key={m.model + m.prompt_version}>
            <TableCell className="font-mono text-xs">{m.model}</TableCell>
            <TableCell className="text-right tabular-nums">{m.analyses}</TableCell>
            <TableCell className="text-right tabular-nums">{(m.valid_rate * 100).toFixed(0)}%</TableCell>
            <TableCell className="text-right tabular-nums">{(m.avg_latency_ms / 1000).toFixed(1)}s</TableCell>
            <TableCell className="text-right tabular-nums">{m.avg_confidence.toFixed(2)}</TableCell>
            <TableCell className="text-right tabular-nums">
              {m.buys} / {m.holds} / {m.sells} / {m.no_actions}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

const AI_EVENTS = ['signal', 'settings.changed'] as const

export function AIPanel({ pollMs = 20_000 }: { pollMs?: number }) {
  const status = usePolling(getAIStatus, pollMs)
  const analyses = usePolling(getAnalyses, pollMs, AI_EVENTS)
  const stats = usePolling(getModelStats, pollMs * 3)

  return (
    <Card className="md:col-span-2">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Bot className="size-5" /> Local AI
        </CardTitle>
        <CardDescription>Ollama on this machine · advisory only, can never place or size trades</CardDescription>
        {status.kind === 'ready' && (
          <CardAction>
            <Badge variant={status.data.mode === 'off' ? 'outline' : 'default'} className="capitalize">
              {status.data.mode}
            </Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="grid gap-6 md:grid-cols-2">
        <div className="space-y-4">
          {status.kind === 'loading' && <Skeleton className="h-24 w-full" />}
          {status.kind === 'error' && (
            <Alert variant="destructive">
              <CircleAlert />
              <AlertTitle>AI status unavailable</AlertTitle>
              <AlertDescription>{friendlyError(status.message)}</AlertDescription>
            </Alert>
          )}
          {status.kind === 'ready' && <StatusDetails s={status.data} />}
          {status.kind === 'ready' && status.data.error && (
            <Alert>
              <CircleAlert />
              <AlertTitle>Ollama not reachable</AlertTitle>
              <AlertDescription>{status.data.error}</AlertDescription>
            </Alert>
          )}
          {stats.kind === 'ready' && <StatsTable rows={stats.data.models} />}
        </div>
        <div className="space-y-2">
          <h3 className="text-sm font-medium">Recent analyses</h3>
          <PollView state={analyses} what="analyses">{(d) => <AnalysisList items={d.analyses} />}</PollView>
        </div>
      </CardContent>
    </Card>
  )
}
