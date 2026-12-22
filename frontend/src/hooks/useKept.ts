import { useState } from 'react'

import type { PollState } from '@/hooks/usePolling'

/** The newest data of a poll, kept through failed refreshes so an open form is
 * not lost. error is set while the last refresh failed. */
export function useKept<T>(st: PollState<T>): { data: T | null; error: string } {
  const [data, setData] = useState<T | null>(null)
  if (st.kind === 'ready' && st.data !== data) setData(st.data)
  return { data: st.kind === 'ready' ? st.data : data, error: st.kind === 'error' ? st.message : '' }
}
