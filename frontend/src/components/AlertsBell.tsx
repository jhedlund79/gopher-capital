import { Bell, BellRing } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'

import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { usePolling } from '@/hooks/usePolling'
import { ago } from '@/lib/format'
import { browserNotifyEnabled, LAST_ALERT_KEY } from '@/lib/notify'
import { cn } from '@/lib/utils'
import { getAlerts } from '@/services/api'

const ALERT_EVENTS = ['alert'] as const
const loadAlerts = (s: AbortSignal) => getAlerts(0, s)

/** Header bell: recent alerts from the backend, an unread dot, and an
 * optional browser notification for each new alert. */
export function AlertsBell() {
  const res = usePolling(loadAlerts, 15_000, ALERT_EVENTS)
  const alerts = useMemo(() => (res.kind === 'ready' ? (res.data.alerts ?? []) : []), [res])
  const [seen, setSeen] = useState(() => Number(localStorage.getItem(LAST_ALERT_KEY) ?? 0))
  const notified = useRef(seen)
  const newest = alerts.length ? alerts[alerts.length - 1].id : 0
  // Alert ids restart with the server; treat a lower newest id as a reset.
  const unread = alerts.filter((a) => a.id > (newest < seen ? 0 : seen)).length

  useEffect(() => {
    if (!browserNotifyEnabled()) return
    for (const a of alerts) {
      if (a.id <= notified.current && newest >= notified.current) continue
      new Notification(`Gopher Capital: ${a.title}`, { body: a.body, tag: `mt-${a.id}` })
    }
    notified.current = newest
  }, [alerts, newest])

  const open = (o: boolean) => {
    if (o && newest) {
      localStorage.setItem(LAST_ALERT_KEY, String(newest))
      setSeen(newest)
    }
  }

  return (
    <Popover onOpenChange={open}>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon" className="relative size-8" aria-label={unread ? `${unread} new alerts` : 'Alerts'}>
          {unread ? <BellRing className="size-4" /> : <Bell className="size-4" />}
          {unread > 0 && (
            <span className="bg-foreground text-background absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] font-semibold tabular-nums">
              {unread > 9 ? '9+' : unread}
            </span>
          )}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-96 p-0">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <span className="text-sm font-semibold">Alerts</span>
          <a href="#/settings?tab=alerts" className="text-muted-foreground hover:text-foreground text-xs underline-offset-4 hover:underline">
            Alert settings
          </a>
        </div>
        <div className="max-h-96 overflow-y-auto">
          {alerts.length === 0 ? (
            <p className="text-muted-foreground px-4 py-8 text-center text-sm">No alerts since the server started.</p>
          ) : (
            [...alerts].reverse().map((a) => (
              <div key={a.id} className="flex gap-3 border-b px-4 py-3 last:border-0">
                <span className={cn('mt-1.5 size-2 shrink-0 rounded-full', a.priority === 'high' ? 'bg-foreground' : 'border-muted-foreground border')} />
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex items-baseline justify-between gap-2">
                    <span className={cn('truncate text-sm', a.priority === 'high' ? 'font-semibold' : 'font-medium')}>{a.title}</span>
                    <span className="text-muted-foreground shrink-0 text-[11px]">{ago(a.time)}</span>
                  </div>
                  <p className="text-muted-foreground text-xs leading-snug">{a.body}</p>
                </div>
              </div>
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}
