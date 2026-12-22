import { AlertOctagon, AlertTriangle, Download, Info, Search } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { Empty } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { human } from '@/lib/format'
import { cn } from '@/lib/utils'
import { exportUrl, getActivity } from '@/services/api'
import type { ActivityItem } from '@/types/api'

const categories: { value: string; label: string; cats: string }[] = [
  { value: 'all', label: 'All', cats: '' },
  { value: 'trading', label: 'Orders', cats: 'order' },
  { value: 'signals', label: 'Signals', cats: 'signal' },
  { value: 'ai', label: 'AI', cats: 'ai' },
  { value: 'risk', label: 'Risk', cats: 'risk' },
  { value: 'alerts', label: 'Alerts', cats: 'alert' },
  { value: 'autopilot', label: 'Autopilot', cats: 'autopilot' },
  { value: 'system', label: 'System', cats: 'system,security,simulation,settings,market,scanner,backtest,report,strategy' },
]

const dayFmt = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', weekday: 'long', month: 'long', day: 'numeric' })
const timeFmt = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hour: 'numeric', minute: '2-digit', second: '2-digit' })

function SeverityIcon({ s }: { s: ActivityItem['severity'] }) {
  const cls = 'size-4 shrink-0'
  if (s === 'critical') return <AlertOctagon className={cn(cls, 'text-negative')} aria-label="critical" />
  if (s === 'warn') return <AlertTriangle className={cn(cls, 'text-warning')} aria-label="warning" />
  return <Info className={cn(cls, 'text-muted-foreground')} aria-label="info" />
}

function Row({ it }: { it: ActivityItem }) {
  const [open, setOpen] = useState(false)
  return (
    <li className="group">
      <button type="button" onClick={() => setOpen((o) => !o)} className="hover:bg-muted/50 flex w-full items-start gap-3 rounded-md px-3 py-2.5 text-left">
        <SeverityIcon s={it.severity} />
        <span className="text-muted-foreground w-20 shrink-0 font-mono text-xs tabular-nums">{timeFmt.format(new Date(it.time))}</span>
        <Badge variant="outline" className="w-20 shrink-0 justify-center text-[10px] uppercase">
          {it.category}
        </Badge>
        {it.symbol ? <span className="w-14 shrink-0 font-mono text-xs font-medium">{it.symbol}</span> : <span className="w-14 shrink-0" />}
        <span className={cn('min-w-0 flex-1 text-sm', it.severity !== 'info' && 'font-medium', !open && 'truncate')}>
          {it.category === 'risk' ? `${human(it.action)}: ` : ''}
          {it.summary}
        </span>
      </button>
      {open && (it.details || it.ref) && (
        <pre className="bg-muted/40 text-muted-foreground mx-3 mb-2 overflow-x-auto rounded-md p-3 font-mono text-[11px] leading-relaxed">
          {it.ref ? `ref: ${it.ref}\n` : ''}
          {it.details ? JSON.stringify(it.details, null, 2) : ''}
        </pre>
      )}
    </li>
  )
}

export function ActivityPage() {
  const [filter, setFilter] = useState('all')
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [items, setItems] = useState<ActivityItem[] | null>(null)
  const [error, setError] = useState('')
  const [more, setMore] = useState(true)
  const paged = useRef(false) // older pages loaded: pause auto-refresh so they stay
  const cats = categories.find((c) => c.value === filter)?.cats ?? ''

  useEffect(() => {
    const t = setTimeout(() => setDebounced(query.trim()), 250)
    return () => clearTimeout(t)
  }, [query])

  const load = useCallback(
    async (before?: string) => {
      try {
        const res = await getActivity({ category: cats, q: debounced, before, limit: 100 })
        if (before) paged.current = true
        setItems((prev) => (before && prev ? [...prev, ...res.items] : res.items))
        setMore(res.items.length === 100)
        setError('')
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      }
    },
    [cats, debounced],
  )

  useEffect(() => {
    setItems(null)
    paged.current = false
    void load()
    const id = setInterval(() => !paged.current && void load(), 15_000)
    return () => clearInterval(id)
  }, [load])

  const groups = useMemo(() => {
    const out: { day: string; items: ActivityItem[] }[] = []
    for (const it of items ?? []) {
      const day = dayFmt.format(new Date(it.time))
      if (out.length === 0 || out[out.length - 1].day !== day) out.push({ day, items: [] })
      out[out.length - 1].items.push(it)
    }
    return out
  }, [items])

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="max-w-full overflow-x-auto">
          <ToggleGroup type="single" variant="outline" size="sm" value={filter} onValueChange={(v) => v && setFilter(v)} aria-label="Category">
            {categories.map((c) => (
              <ToggleGroupItem key={c.value} value={c.value} className="px-3">
                {c.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>
        <div className="relative min-w-56 flex-1">
          <Search className="text-muted-foreground pointer-events-none absolute top-2.5 left-2.5 size-4" />
          <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search events, e.g. AAPL, halted, rejected" className="pl-8" aria-label="Search activity" />
        </div>
        <Button variant="outline" size="sm" asChild>
          <a href={exportUrl('activity.csv')}>
            <Download /> CSV
          </a>
        </Button>
      </div>
      <Card className="py-2">
        <CardContent className="px-2">
          {error && <p className="text-muted-foreground p-4 text-sm">{friendlyError(error)}</p>}
          {items === null && !error && <Skeleton className="m-2 h-64" />}
          {items?.length === 0 && <Empty>No matching activity.</Empty>}
          {groups.map((g) => (
            <section key={g.day} className="py-1">
              <h3 className="bg-card text-muted-foreground sticky top-14 z-[1] px-3 py-2 text-xs font-semibold tracking-wide uppercase">{g.day}</h3>
              <ul className="divide-border/60 divide-y">
                {g.items.map((it) => (
                  <Row key={it.id} it={it} />
                ))}
              </ul>
            </section>
          ))}
          {items && items.length > 0 && more && (
            <div className="p-3 text-center">
              <Button variant="ghost" size="sm" onClick={() => void load(items[items.length - 1].time)}>
                Load older
              </Button>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
