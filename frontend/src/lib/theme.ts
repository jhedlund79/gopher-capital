import { useSyncExternalStore } from 'react'

export type Theme = 'light' | 'dark' | 'system'

/** localStorage key; index.html reads it too, to avoid a flash on load. */
export const THEME_KEY = 'gopher-capital.theme'

const listeners = new Set<() => void>()
const media = () => (typeof window !== 'undefined' ? window.matchMedia?.('(prefers-color-scheme: dark)') : undefined)

export function getTheme(): Theme {
  const v = typeof localStorage !== 'undefined' ? localStorage.getItem(THEME_KEY) : null
  return v === 'light' || v === 'dark' ? v : 'system'
}

export function resolvedTheme(theme = getTheme()): 'light' | 'dark' {
  if (theme !== 'system') return theme
  return media()?.matches ? 'dark' : 'light'
}

function apply() {
  document.documentElement.classList.toggle('dark', resolvedTheme() === 'dark')
  listeners.forEach((l) => l())
}

export function setTheme(t: Theme) {
  if (t === 'system') localStorage.removeItem(THEME_KEY)
  else localStorage.setItem(THEME_KEY, t)
  apply()
}

/** Applies the stored theme and follows OS changes while on "system". */
export function initTheme() {
  apply()
  media()?.addEventListener?.('change', () => getTheme() === 'system' && apply())
}

const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}

/** The chosen theme ('system' included). */
export const useTheme = () => useSyncExternalStore(subscribe, getTheme, () => 'system' as Theme)

/** The theme actually shown, for components that draw their own colors (charts). */
export const useResolvedTheme = () => useSyncExternalStore(subscribe, () => resolvedTheme(), () => 'light' as const)
