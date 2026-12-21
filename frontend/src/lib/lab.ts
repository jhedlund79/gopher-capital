import type { RuleStrategy } from '@/types/api'

/** Where a rule strategy came from, in words. */
export function sourceLabel(r: Pick<RuleStrategy, 'source' | 'model'>): string {
  if (r.source === 'lab:ai') return r.model ? `Local AI · ${r.model}` : 'Local AI'
  if (r.source === 'lab:seed') return 'Built-in seed'
  return r.source
}

/** Whether the UI offers Activate (the backend checks again). Only
 * evaluated strategies that passed every gate can be activated. */
export function canActivate(r: Pick<RuleStrategy, 'status' | 'evaluation'>): boolean {
  return r.status !== 'active' && r.status !== 'rejected' && !!r.evaluation?.passed
}
