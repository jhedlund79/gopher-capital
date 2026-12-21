import { useSyncExternalStore } from 'react'

/** Small in-app notifications (bottom right). Monochrome: the kind only
 * changes the icon and weight. */
export type ToastKind = 'success' | 'error' | 'info'

export interface Toast {
  id: number
  kind: ToastKind
  title: string
  body?: string
}

const DURATION_MS = 5_000
let items: Toast[] = []
let next = 1
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

export function dismissToast(id: number) {
  items = items.filter((t) => t.id !== id)
  emit()
}

export function toast(t: Omit<Toast, 'id'>): number {
  const id = next++
  items = [...items.slice(-2), { ...t, id }]
  emit()
  setTimeout(() => dismissToast(id), t.kind === 'error' ? DURATION_MS * 2 : DURATION_MS)
  return id
}

const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}

export const useToasts = () => useSyncExternalStore(subscribe, () => items, () => items)
