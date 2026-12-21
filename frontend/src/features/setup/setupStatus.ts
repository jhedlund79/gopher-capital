import { useEffect, useSyncExternalStore } from 'react'

import { getSetupStatus } from '@/services/api'
import type { SetupStatus } from '@/types/api'

export type SetupState =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'ready'; data: SetupStatus; checking: boolean }

// One shared copy so the header, the wizard and Settings agree.
let state: SetupState = { kind: 'loading' }
let inflight: Promise<void> | undefined
const listeners = new Set<() => void>()

function set(s: SetupState) {
  state = s
  listeners.forEach((l) => l())
}

/** Runs the checks again (Alpaca and Ollama are probed, so this takes a moment). */
export function refreshSetup(): Promise<void> {
  if (inflight) return inflight
  if (state.kind === 'ready') set({ ...state, checking: true })
  inflight = getSetupStatus()
    .then((data) => {
      // An older server (or a proxy page) may answer without steps.
      if (!data || !Array.isArray(data.steps)) throw new Error('unexpected response from /setup/status')
      set({ kind: 'ready', data, checking: false })
    })
    .catch((e: unknown) => set({ kind: 'error', message: e instanceof Error ? e.message : String(e) }))
    .finally(() => {
      inflight = undefined
    })
  return inflight
}

/** The latest setup status; the first caller triggers the first check. */
export function useSetupStatus(): SetupState {
  const s = useSyncExternalStore(
    (l) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
    () => state,
  )
  useEffect(() => {
    if (state.kind === 'loading' && !inflight) void refreshSetup()
  }, [])
  return s
}

/** For tests. */
export function resetSetupStatus() {
  state = { kind: 'loading' }
  inflight = undefined
}
