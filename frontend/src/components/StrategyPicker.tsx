import { Check } from 'lucide-react'

import { strategyName } from '@/lib/strategies'
import { cn } from '@/lib/utils'
import type { StrategyInfo } from '@/types/api'

export function StrategyPicker({ all, selected, onChange, id = 'strategies' }: {
  all: StrategyInfo[]
  selected: string[]
  onChange: (ids: string[]) => void
  id?: string
}) {
  if (all.length === 0) return <p className="text-muted-foreground text-sm">Enabled strategies</p>
  const toggle = (sid: string) => {
    const on = selected.includes(sid)
    if (on && selected.length === 1) return // keep one
    onChange(on ? selected.filter((x) => x !== sid) : all.filter((s) => s.id === sid || selected.includes(s.id)).map((s) => s.id))
  }
  return (
    <div id={id} role="group" aria-label="Strategies" className="flex flex-wrap gap-2">
      {all.map((s) => {
        const on = selected.includes(s.id)
        return (
          <button key={s.id} type="button" aria-pressed={on} onClick={() => toggle(s.id)}
            title={on && selected.length === 1 ? 'At least one strategy is needed' : s.description}
            className={cn(
              'inline-flex h-9 items-center gap-2 rounded-md border px-3 text-sm transition-colors',
              on ? 'bg-foreground text-background border-foreground' : 'hover:bg-muted text-muted-foreground',
            )}>
            <span className={cn('flex size-4 items-center justify-center rounded-sm border', on ? 'border-background' : 'border-muted-foreground/50')}>
              {on && <Check className="size-3" aria-hidden />}
            </span>
            {strategyName(s.id) || s.name}
            {(s.enabled ?? s.active) && <span className={cn('text-[10px] tracking-wide uppercase', on ? 'text-background/70' : 'text-muted-foreground')}>live</span>}
          </button>
        )
      })}
    </div>
  )
}
