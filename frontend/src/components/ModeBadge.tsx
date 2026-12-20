import { FlaskConical, ShieldAlert } from 'lucide-react'

import { Badge } from '@/components/ui/badge'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { usePolling } from '@/hooks/usePolling'
import { getHealth } from '@/services/api'

/** Which account the dashboard shows. Always visible so simulated results
 * can never be mistaken for a paper or live brokerage account (PROJECT.md §11). */
export function ModeBadge() {
  const h = usePolling(getHealth, 60_000)
  const mode: string = h.kind === 'ready' ? h.data.trading_mode : 'simulation'
  const live = h.kind === 'ready' && h.data.live_trading_enabled
  const label = live ? 'LIVE' : mode === 'paper' ? 'PAPER' : 'SIMULATION'
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge
          variant={live ? 'destructive' : 'outline'}
          className="h-6 shrink-0 gap-1.5 overflow-visible rounded-md px-2 font-mono text-[11px] font-semibold tracking-wider"
          data-testid="mode-badge"
        >
          {live ? <ShieldAlert className="size-3.5" /> : <FlaskConical className="size-3.5" />}
          <span className="hidden @2xl/hdr:inline">{label}</span>
          <span className="@2xl/hdr:hidden">{label === 'SIMULATION' ? 'SIM' : label}</span>
        </Badge>
      </TooltipTrigger>
      <TooltipContent className="max-w-64">
        {live
          ? 'Live trading is enabled: orders use real money.'
          : label === 'PAPER'
            ? 'Alpaca paper account: real order routing, virtual money.'
            : 'Simulated account with virtual money. No orders reach any broker.'}
      </TooltipContent>
    </Tooltip>
  )
}
