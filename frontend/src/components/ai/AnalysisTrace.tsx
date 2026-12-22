// AnalysisTrace shows one local-model review as an AI Elements style trace
// (shadcn/ui "Chain of Thought", "Reasoning", "Tool" and "Context" patterns,
// built on the Trace component). It is read-only: nothing here can change a
// trade, it only explains what the model saw and said.
import { Brain, CircleCheck, CircleX, FileText, Gauge, MessageSquareCode, ShieldCheck, ShieldX } from 'lucide-react'

import { Badge } from '@/components/ui/badge'
import { HoverCard, HoverCardContent, HoverCardTrigger } from '@/components/ui/hover-card'
import { Progress } from '@/components/ui/progress'
import {
  Trace,
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from '@/components/ui/trace'
import { gateVerdict, proposalOf } from '@/lib/ai'
import { ago } from '@/lib/format'
import type { AIStatus, Analysis } from '@/types/api'

const seconds = (ms: number) => `${(ms / 1000).toFixed(1)}s`

function Raw({ text }: { text: string }) {
  return (
    <pre className="bg-muted text-foreground max-h-72 overflow-auto rounded-md p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap">
      {text}
    </pre>
  )
}

/** Context: how much of the model's context window the prompt used. */
export function ContextUsage({ a, numCtx }: { a: Analysis; numCtx?: number }) {
  const used = (a.prompt_tokens ?? 0) + (a.completion_tokens ?? 0)
  if (!used) return null
  const pct = numCtx ? Math.min(100, (used / numCtx) * 100) : undefined
  return (
    <HoverCard openDelay={150} closeDelay={50}>
      <HoverCardTrigger asChild>
        <button
          type="button"
          className="text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 inline-flex items-center gap-1 rounded-md text-xs tabular-nums outline-none focus-visible:ring-3"
          aria-label="Context window usage"
        >
          <Gauge className="size-3.5" />
          {pct !== undefined ? (pct < 1 ? '<1%' : `${Math.round(pct)}%`) : `${used.toLocaleString()} tok`}
        </button>
      </HoverCardTrigger>
      <HoverCardContent align="end" className="w-64 space-y-3">
        <div className="flex items-baseline justify-between text-xs">
          <span className="font-medium">Context window</span>
          <span className="text-muted-foreground tabular-nums">
            {used.toLocaleString()}
            {numCtx ? ` / ${numCtx.toLocaleString()}` : ''} tokens
          </span>
        </div>
        {pct !== undefined && <Progress value={pct} aria-label="Context used" />}
        <dl className="grid grid-cols-[1fr_auto] gap-y-1 text-xs">
          <dt className="text-muted-foreground">Prompt</dt>
          <dd className="tabular-nums">{(a.prompt_tokens ?? 0).toLocaleString()}</dd>
          <dt className="text-muted-foreground">Reply</dt>
          <dd className="tabular-nums">{(a.completion_tokens ?? 0).toLocaleString()}</dd>
          <dt className="text-muted-foreground">Latency</dt>
          <dd className="tabular-nums">{seconds(a.latency_ms)}</dd>
        </dl>
        <p className="text-muted-foreground text-[11px] leading-snug">Runs locally in Ollama. No tokens leave this machine and nothing is billed.</p>
      </HoverCardContent>
    </HoverCard>
  )
}

export interface AnalysisTraceProps {
  analysis: Analysis
  /** AI mode and threshold; when given, the last step explains the gate. */
  mode?: AIStatus['mode']
  minConfidence?: number
  numCtx?: number
  /** Open the reasoning step by default. */
  defaultOpen?: boolean
}

export function AnalysisTrace({ analysis: a, mode, minConfidence = 0, numCtx, defaultOpen = false }: AnalysisTraceProps) {
  const r = a.recommendation
  const proposal = proposalOf(a.prompt)
  const verdict = mode ? gateVerdict(a, mode, minConfidence) : undefined

  return (
    <article className="space-y-3 py-3" aria-label={`AI review of ${a.symbol}`}>
      <header className="flex items-center justify-between gap-3">
        <span className="flex min-w-0 items-center gap-2">
          <span className="font-mono text-sm font-medium">{a.symbol}</span>
          {a.valid && r ? (
            <Badge variant={r.action === 'BUY' ? 'success' : 'outline'}>
              {r.action} {r.confidence.toFixed(2)}
            </Badge>
          ) : (
            <Badge variant="outline">
              <CircleX /> Invalid
            </Badge>
          )}
          <span className="text-muted-foreground truncate font-mono text-[11px]">{a.model}</span>
        </span>
        <span className="flex shrink-0 items-center gap-3">
          <ContextUsage a={a} numCtx={numCtx} />
          <span className="text-muted-foreground text-xs">{ago(a.created_at)}</span>
        </span>
      </header>

      <Trace>
        {/* 1. Prompt (Tool pattern: what went in) */}
        {a.prompt ? (
          <TraceCollapsible>
            <TraceCollapsibleTrigger>
              <TraceLine>
                <TraceIcon>
                  <FileText />
                </TraceIcon>
                <TraceTitle>{proposal ? `Strategy proposed ${proposal.split(' (')[0]}` : 'Built the review prompt'}</TraceTitle>
                {a.prompt_tokens ? <TraceDescription>{a.prompt_tokens.toLocaleString()} tokens</TraceDescription> : null}
              </TraceLine>
            </TraceCollapsibleTrigger>
            <TraceCollapsibleContent>
              <p className="mb-2 text-xs">Market data only: indicators, strategy checks and recent bars. No balances, orders or keys.</p>
              <Raw text={a.prompt} />
            </TraceCollapsibleContent>
          </TraceCollapsible>
        ) : (
          <TraceLine>
            <TraceIcon>
              <FileText />
            </TraceIcon>
            <TraceTitle>{proposal ? `Strategy proposed ${proposal}` : 'Strategy sent an entry signal'}</TraceTitle>
          </TraceLine>
        )}

        {/* 2. Model reply (Tool pattern: what came out, before validation) */}
        {a.response_raw ? (
          <TraceCollapsible>
            <TraceCollapsibleTrigger>
              <TraceLine>
                <TraceIcon>
                  <MessageSquareCode />
                </TraceIcon>
                <TraceTitle>Model replied</TraceTitle>
                <TraceDescription>
                  {seconds(a.latency_ms)}
                  {a.completion_tokens ? ` · ${a.completion_tokens.toLocaleString()} tokens` : ''}
                </TraceDescription>
              </TraceLine>
            </TraceCollapsibleTrigger>
            <TraceCollapsibleContent>
              <Raw text={a.response_raw} />
            </TraceCollapsibleContent>
          </TraceCollapsible>
        ) : (
          <TraceLine status={a.valid ? undefined : 'error'}>
            <TraceIcon>
              <MessageSquareCode />
            </TraceIcon>
            <TraceTitle>{a.latency_ms ? 'Model replied' : 'No reply from the model'}</TraceTitle>
            {a.latency_ms ? <TraceDescription>{seconds(a.latency_ms)}</TraceDescription> : null}
          </TraceLine>
        )}

        {/* 3. Validation */}
        <TraceLine status={a.valid ? undefined : 'error'}>
          <TraceIcon>{a.valid ? <CircleCheck /> : <CircleX />}</TraceIcon>
          <TraceTitle className="whitespace-normal">{a.valid ? 'Reply passed schema validation' : `Rejected: ${a.error ?? 'invalid reply'}`}</TraceTitle>
        </TraceLine>

        {/* 4. Reasoning */}
        {a.valid && r && (
          <TraceCollapsible defaultOpen={defaultOpen}>
            <TraceCollapsibleTrigger>
              <TraceLine>
                <TraceIcon>
                  <Brain />
                </TraceIcon>
                <TraceTitle>Reasoning</TraceTitle>
                {r.suggested_holding_period ? <TraceDescription>hold {r.suggested_holding_period}</TraceDescription> : null}
              </TraceLine>
            </TraceCollapsibleTrigger>
            <TraceCollapsibleContent className="space-y-2 text-sm">
              <p className="text-foreground/90">{r.reasoning}</p>
              {r.risk_flags.length > 0 && (
                <div className="flex flex-wrap gap-1">
                  {r.risk_flags.map((f) => (
                    <Badge key={f} variant="secondary">
                      {f}
                    </Badge>
                  ))}
                </div>
              )}
            </TraceCollapsibleContent>
          </TraceCollapsible>
        )}

        {/* 5. What the deterministic gate did with it */}
        {verdict && (
          <TraceLine status={verdict.allowed ? undefined : 'error'} className={verdict.allowed ? 'text-foreground' : undefined}>
            <TraceIcon>{verdict.allowed ? <ShieldCheck /> : <ShieldX />}</TraceIcon>
            <TraceTitle className="whitespace-normal">{verdict.reason}</TraceTitle>
          </TraceLine>
        )}
      </Trace>
    </article>
  )
}
