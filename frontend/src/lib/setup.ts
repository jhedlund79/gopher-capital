import { useSyncExternalStore } from 'react'

/** localStorage key: the user hid the setup wizard ("don't show again"). */
export const SETUP_DISMISSED_KEY = 'gopher-capital.setupDismissed'

let open = false
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

/** Opens the first-run setup wizard (from Settings, the command palette, …). */
export function openSetup() {
  open = true
  emit()
}

export function closeSetup() {
  open = false
  emit()
}

export function useSetupOpen(): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
    () => open,
  )
}

export function setupDismissed(): boolean {
  try {
    return localStorage.getItem(SETUP_DISMISSED_KEY) === '1'
  } catch {
    return false
  }
}

export function setSetupDismissed(v: boolean) {
  try {
    if (v) localStorage.setItem(SETUP_DISMISSED_KEY, '1')
    else localStorage.removeItem(SETUP_DISMISSED_KEY)
  } catch {
    /* storage unavailable (private mode): the wizard just shows again */
  }
}
