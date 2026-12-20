import { Badge } from '@/components/ui/badge'
import { strategyLabel, strategyName } from '@/lib/strategies'
import { cn } from '@/lib/utils'

/** Small outline badge naming the strategy behind a trade or signal. */
export function StrategyBadge({ id, className }: { id?: string; className?: string }) {
  if (!id) return <span className="text-muted-foreground text-xs">—</span>
  return (
    <Badge variant="outline" title={strategyName(id)} className={cn('text-muted-foreground font-normal', className)}>
      {strategyLabel(id)}
    </Badge>
  )
}
