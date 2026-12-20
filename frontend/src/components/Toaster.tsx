import { CircleAlert, CircleCheck, Info, X } from 'lucide-react'

import { dismissToast, useToasts } from '@/lib/toast'
import { cn } from '@/lib/utils'

const icons = { success: CircleCheck, error: CircleAlert, info: Info }

/** Renders toasts from lib/toast. Mounted once in the app shell. */
export function Toaster() {
  const toasts = useToasts()
  return (
    <ol aria-live="polite" className="pointer-events-none fixed right-4 bottom-4 z-[100] flex w-[min(24rem,calc(100vw-2rem))] flex-col gap-2" data-testid="toaster">
      {toasts.map((t) => {
        const Icon = icons[t.kind]
        return (
          <li key={t.id} role={t.kind === 'error' ? 'alert' : 'status'}
            className={cn('bg-popover text-popover-foreground animate-in fade-in-0 slide-in-from-bottom-2 pointer-events-auto flex items-start gap-3 rounded-lg border p-3.5 shadow-lg',
              t.kind === 'error' && 'border-foreground/40')}>
            <Icon className={cn('mt-0.5 size-4 shrink-0', t.kind === 'info' && 'text-muted-foreground')} aria-hidden />
            <div className="min-w-0 flex-1 space-y-0.5">
              <p className="text-sm leading-snug font-semibold">{t.title}</p>
              {t.body && <p className="text-muted-foreground text-xs leading-relaxed">{t.body}</p>}
            </div>
            <button type="button" onClick={() => dismissToast(t.id)} aria-label="Dismiss"
              className="text-muted-foreground hover:text-foreground -m-1 rounded p-1 transition-colors">
              <X className="size-3.5" />
            </button>
          </li>
        )
      })}
    </ol>
  )
}
