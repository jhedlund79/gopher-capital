import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useLiveStatus } from '@/hooks/useLiveEvents'
import { ago } from '@/lib/format'
import { cn } from '@/lib/utils'

const labels = { live: 'Live', connecting: 'Connecting', offline: 'Polling' } as const

/** Header dot showing whether live updates are streaming. */
export function LiveIndicator() {
  const { status, lastEventAt } = useLiveStatus()
  if (status === 'unsupported') return null
  const live = status === 'live'
  const hint =
    status === 'live'
      ? `Live updates on: changes appear immediately${lastEventAt ? ` (last event ${ago(new Date(lastEventAt).toISOString())})` : ''}.`
      : status === 'connecting'
        ? 'Connecting to live updates…'
        : 'Live updates unavailable; the dashboard refreshes on its regular schedule and reconnects automatically.'
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span role="status" aria-label={`Live updates: ${labels[status]}`} data-testid="live-indicator" data-status={status}
          className="text-muted-foreground hidden h-6 items-center gap-1.5 rounded-md px-1.5 text-xs font-medium md:flex">
          <span className="relative flex size-2">
            {live && lastEventAt && (
              // One soft pulse per event (restarted by the key).
              <span key={lastEventAt}
                className="bg-foreground/50 absolute inline-flex size-full animate-[ping_1.2s_cubic-bezier(0,0,0.2,1)_1] rounded-full opacity-0 motion-reduce:hidden" />
            )}
            <span className={cn('relative inline-flex size-2 rounded-full',
              live ? 'bg-foreground' : status === 'connecting' ? 'bg-muted-foreground/60 animate-pulse' : 'border-muted-foreground border')} />
          </span>
          <span className={cn(live && 'text-foreground')}>{labels[status]}</span>
        </span>
      </TooltipTrigger>
      <TooltipContent className="max-w-64">{hint}</TooltipContent>
    </Tooltip>
  )
}
