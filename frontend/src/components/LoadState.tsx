import { CircleAlert } from 'lucide-react'
import type { ReactNode } from 'react'

import { Skeleton } from '@/components/ui/skeleton'
import type { PollState } from '@/hooks/usePolling'
import { cn } from '@/lib/utils'

/** Turns "/path failed: HTTP 500 – detail" into "detail (HTTP 500)". */
export function friendlyError(message: string): string {
  const m = /^\S+ failed: HTTP (\d+)(?: – (.*))?$/.exec(message)
  if (!m) return message
  return m[2] ? `${m[2].charAt(0).toUpperCase()}${m[2].slice(1)} (HTTP ${m[1]})` : `The server answered HTTP ${m[1]}.`
}

/** A compact, non-alarming error line for one card or table. */
export function InlineError({ what, message, className }: { what: string; message: string; className?: string }) {
  return (
    <div role="alert" className={cn('text-muted-foreground flex items-start gap-2 rounded-md border border-dashed px-3 py-3 text-sm', className)}>
      <CircleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
      <div>
        <p className="text-foreground font-medium">Could not load {what}</p>
        <p className="text-xs">{friendlyError(message)} Retrying automatically.</p>
      </div>
    </div>
  )
}

/** Skeleton while loading, an error line on failure, children when ready. */
export function PollView<T>({ state, what, skeleton = 'h-24', children }: {
  state: PollState<T>
  what: string
  skeleton?: string
  children: (data: T) => ReactNode
}) {
  if (state.kind === 'loading') return <Skeleton className={cn('w-full', skeleton)} aria-label={`Loading ${what}`} />
  if (state.kind === 'error') return <InlineError what={what} message={state.message} />
  return <>{children(state.data)}</>
}
