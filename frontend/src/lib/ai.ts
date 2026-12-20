// Helpers for explaining stored AI analyses in the dashboard.
import type { AIStatus, Analysis } from '@/types/api'

export interface GateVerdict {
  allowed: boolean
  reason: string
}

/** Mirrors the backend's EntryVerdict so the trace can say what the gate did. */
export function gateVerdict(a: Analysis, mode: AIStatus['mode'], minConfidence: number): GateVerdict {
  if (mode !== 'gate') return { allowed: true, reason: `AI ${mode}: the strategy decides` }
  const r = a.recommendation
  if (!a.valid || !r) return { allowed: false, reason: 'No valid AI answer, so the entry is blocked (fail safe)' }
  if (r.action !== 'BUY') return { allowed: false, reason: `AI said ${r.action}, so the entry is blocked` }
  if (r.confidence < minConfidence)
    return { allowed: false, reason: `BUY confidence ${r.confidence.toFixed(2)} is below ${minConfidence.toFixed(2)}, so the entry is blocked` }
  return { allowed: true, reason: `BUY ${r.confidence.toFixed(2)} meets ${minConfidence.toFixed(2)}, so the entry may go ahead` }
}

/** Pulls the strategy's proposal line out of the stored prompt. */
export function proposalOf(prompt?: string): string | undefined {
  const m = prompt?.match(/^Strategy proposal: (.+)$/m)
  return m?.[1]
}
