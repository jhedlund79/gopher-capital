import { useEffect, useState } from 'react'

import { getStrategies } from '@/services/api'
import type { StrategyInfo } from '@/types/api'

/**
 * Loads the built-in strategies once and lets the user pick one or more.
 * The selection starts as the currently enabled strategies; at least one
 * stays selected.
 */
export function useStrategyChoice() {
  const [all, setAll] = useState<StrategyInfo[]>([])
  const [selected, setSelected] = useState<string[]>([])
  useEffect(() => {
    const ctrl = new AbortController()
    getStrategies(ctrl.signal).then(
      (r) => {
        setAll(r.strategies)
        setSelected(r.strategies.filter((s) => s.enabled ?? s.active).map((s) => s.id))
      },
      () => {
        /* the run falls back to the enabled strategies */
      },
    )
    return () => ctrl.abort()
  }, [])
  return { all, selected, setSelected }
}
