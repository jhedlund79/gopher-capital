import { human } from '@/lib/format'
import type { ProfilesView } from '@/types/api'

/** Backtest variants that switch one protection rule on over the current settings. */
export const protectionVariants = [
  { id: 'rising_stop', name: 'Current + rising stop', summary: 'Your settings, with the stop following the price up once a trade is in profit' },
  { id: 'limit_similar', name: 'Current + similar-stock limit', summary: 'Your settings, skipping stocks that move like one already held' },
]

/** Display name for a backtest variant (a risk profile ID, "current" or a protection variant). */
export const variantLabel = (v: string) =>
  v === 'current' ? 'Current settings' : (protectionVariants.find((x) => x.id === v)?.name ?? human(v))

/** Display name for a risk profile ID ("custom" when no preset matches). */
export function profileName(id: string, view?: ProfilesView): string {
  if (id === 'custom') return 'Custom'
  return view?.profiles.find((p) => p.id === id)?.name ?? human(id)
}

const REQUEST_EVENT = 'gopher-capital:risk-profile'

/** Asks the header risk switch to confirm a profile (used by the command palette). */
export function requestRiskProfile(id: string) {
  window.dispatchEvent(new CustomEvent<string>(REQUEST_EVENT, { detail: id }))
}

export function onRiskProfileRequest(cb: (id: string) => void): () => void {
  const h = (e: Event) => cb((e as CustomEvent<string>).detail)
  window.addEventListener(REQUEST_EVENT, h)
  return () => window.removeEventListener(REQUEST_EVENT, h)
}
