import { Info } from 'lucide-react'
import type { ReactNode } from 'react'

/** Standing context for a page, quieter than an alert: always true, nothing to do. */
export function Disclaimer({ title, children }: { title: string; children: ReactNode }) {
  return (
    <p className="text-muted-foreground flex gap-2.5 text-sm">
      <Info className="mt-0.5 size-4 shrink-0" aria-hidden />
      <span className="max-w-4xl"><span className="text-foreground font-medium">{title}</span> {children}</span>
    </p>
  )
}
