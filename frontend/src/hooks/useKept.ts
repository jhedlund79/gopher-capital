import { useState } from 'react'

import type { PollState } from '@/hooks/usePolling'

/** The newest data of a poll, kept through failed refreshes so an open form is
 * not lost, and kept as the same object while nothing changed so charts keep
 * their zoom. error is set while the last refresh failed. */
export function useKept<T>(st: PollState<T>): { data: T | null; error: string } {
  const [kept, setKept] = useState<{ seen: T; data: T; text: string } | null>(null)
  if (st.kind === 'ready' && st.data !== kept?.seen) {
    const text = JSON.stringify(st.data)
    setKept({ seen: st.data, data: kept && kept.text === text ? kept.data : st.data, text })
  }
  return { data: kept ? kept.data : null, error: st.kind === 'error' ? st.message : '' }
}
