import { request } from '@/services/request'
import type { Scoreboard } from '@/types/scoreboard'

export const getScoreboard = (signal?: AbortSignal) =>
  request<Scoreboard>('/scoreboard', { signal }).then((b) => {
    if (!b?.runs?.rows || !b.tests?.rows) throw new Error('unexpected scoreboard response')
    return b
  })
