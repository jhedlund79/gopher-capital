import type { ReactNode } from 'react'

import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { navigate, useHashParams, useHashRoute } from '@/hooks/useHashRoute'
import { cn } from '@/lib/utils'

export interface PageTab {
  value: string
  label: string
  /** Small number after the label, e.g. how many rows the tab holds. */
  count?: number
  content: ReactNode
  /** Stay mounted while hidden, so half-edited forms survive a tab switch. */
  keep?: boolean
}

/** A page's sections as tabs. The open tab is in the address
 * ("#/settings?tab=alerts"), so other pages can link straight to it. */
export function PageTabs({ tabs, fallback = tabs[0].value, className }: { tabs: PageTab[]; fallback?: string; className?: string }) {
  const route = useHashRoute()
  const wanted = useHashParams().get('tab')
  const value = tabs.some((t) => t.value === wanted) ? wanted! : fallback
  return (
    <Tabs value={value} onValueChange={(v) => navigate(`${route}?tab=${v}`)} className={cn('gap-5', className)}>
      <div className="-mx-4 overflow-x-auto px-4 md:mx-0 md:px-0">
        <TabsList>
          {tabs.map((t) => (
            <TabsTrigger key={t.value} value={t.value} className="px-3">
              {t.label}
              {t.count !== undefined && <span className="text-muted-foreground text-xs tabular-nums">{t.count}</span>}
            </TabsTrigger>
          ))}
        </TabsList>
      </div>
      {tabs.map((t) => (
        <TabsContent key={t.value} value={t.value} forceMount={t.keep || undefined} className="min-w-0 space-y-6 data-[state=inactive]:hidden">
          {t.content}
        </TabsContent>
      ))}
    </Tabs>
  )
}
