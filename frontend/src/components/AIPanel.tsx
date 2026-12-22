import { CircleAlert, CircleCheck, CircleX } from 'lucide-react'

import { Kpi, KpiGroup } from '@/components/sim'
import { AnalysisTrace } from '@/components/ai/AnalysisTrace'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { PollView, friendlyError } from '@/components/LoadState'
import { usePolling } from '@/hooks/usePolling'
import { getAIStatus, getAnalyses } from '@/services/api'
import type { AIStatus, Analysis } from '@/types/api'

const modeText: Record<AIStatus['mode'], [string, string]> = {
  off: ['Off', 'The strategy decides alone'],
  advisory: ['Advisory', 'Opinions are recorded, never decide'],
  gate: ['Gate', 'Entries also need an AI BUY'],
}

/** Mode, model and connection in one strip above the tabs. */
export function AIStatusStrip({ pollMs = 20_000 }: { pollMs?: number }) {
  const status = usePolling(getAIStatus, pollMs)
  if (status.kind === 'loading') return <Skeleton className="h-20 w-full" />
  if (status.kind === 'error')
    return (
      <Alert variant="destructive">
        <CircleAlert />
        <AlertTitle>AI status unavailable</AlertTitle>
        <AlertDescription>{friendlyError(status.message)}</AlertDescription>
      </Alert>
    )
  const s = status.data
  const [mode, modeHint] = modeText[s.mode]
  const conn = s.mode === 'off' ? 'Not used' : !s.reachable ? 'Unreachable' : 'Reachable'
  return (
    <div className="space-y-4">
      <KpiGroup className="grid-cols-1 sm:grid-cols-3" data-testid="ai-status">
        <Kpi label="Mode" value={mode} sub={s.mode === 'gate' ? `${modeHint} at ${Math.round(s.min_confidence * 100)}% confidence or more` : modeHint} />
        <Kpi label="Model" value={<span className="block truncate font-mono text-lg">{s.model || '—'}</span>} sub={`Prompt ${s.prompt_version}`} />
        <Kpi label="Ollama"
          value={
            <span className="inline-flex items-center gap-2">
              {s.mode !== 'off' && (s.reachable && s.model_installed ? <CircleCheck className="text-positive size-4" /> : <CircleX className="text-negative size-4" />)}
              {conn}
            </span>
          }
          sub={s.mode === 'off' ? 'AI is off' : s.reachable ? (s.model_installed ? 'Model installed' : 'Model NOT installed') : 'Runs on this computer'} />
      </KpiGroup>
      {s.error && (
        <Alert variant="warning">
          <CircleAlert />
          <AlertTitle>Ollama not reachable</AlertTitle>
          <AlertDescription>{s.error}</AlertDescription>
        </Alert>
      )}
    </div>
  )
}

function AnalysisList({ items, status }: { items: Analysis[]; status?: AIStatus }) {
  if (items.length === 0) return <p className="text-muted-foreground text-sm">No analyses yet. They run for each new entry signal.</p>
  return (
    <div className="divide-y">
      {items.map((a, i) => (
        <AnalysisTrace
          key={a.id}
          analysis={a}
          // Shadow models (AI leaderboard) are recorded but never gate trades.
          mode={status && a.model === status.model ? status.mode : undefined}
          minConfidence={status?.min_confidence}
          numCtx={status?.num_ctx}
          defaultOpen={i === 0}
        />
      ))}
    </div>
  )
}

const AI_EVENTS = ['signal', 'settings.changed'] as const

/** Every recorded review, newest first. */
export function AIReviews({ pollMs = 20_000 }: { pollMs?: number }) {
  const status = usePolling(getAIStatus, pollMs)
  const analyses = usePolling(getAnalyses, pollMs, AI_EVENTS)
  return (
    <Card>
      <CardHeader>
        <CardTitle>Recent analyses</CardTitle>
        <CardDescription>What the model was shown, what it answered and what happened next. It can never place or size a trade.</CardDescription>
      </CardHeader>
      <CardContent>
        <PollView state={analyses} what="analyses">{(d) => <AnalysisList items={d.analyses} status={status.kind === 'ready' ? status.data : undefined} />}</PollView>
      </CardContent>
    </Card>
  )
}
