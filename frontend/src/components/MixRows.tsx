import { Plus, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { num } from '@/lib/format'
import { mixRow, type MixRow } from '@/lib/mix'

const pct = (x: number) => x.toFixed(2).replace(/\.?0+$/, '')

/** The lines of a mix: tickers with their share. rest says what happens to a
 * share that is not given out. */
export function MixRows({ rows, onChange, max, rest }: { rows: MixRow[]; onChange: (rows: MixRow[]) => void; max: number; rest: string }) {
  const total = rows.reduce((s, r) => s + (num(r.pct, 0) || 0), 0)
  const edit = (key: number, change: Partial<MixRow>) => onChange(rows.map((r) => (r.key === key ? { ...r, ...change } : r)))
  const even = () => {
    const n = rows.filter((r) => r.symbol.trim()).length
    if (n) onChange(rows.map((r) => ({ ...r, pct: r.symbol.trim() ? String(Math.floor(10_000 / n) / 100) : '' })))
  }
  return (
    <div className="space-y-2">
      <div className="grid gap-x-6 gap-y-2 sm:grid-cols-2 xl:grid-cols-3">
        {rows.map((r, i) => (
          <div key={r.key} className="flex items-center gap-2">
            <Input aria-label={`Ticker ${i + 1}`} placeholder="Ticker" className="min-w-0 flex-1 font-mono uppercase" maxLength={10} value={r.symbol} onChange={(e) => edit(r.key, { symbol: e.target.value })} />
            <Input aria-label={`Share ${i + 1} in percent`} placeholder="0" inputMode="decimal" className="w-20 text-right tabular-nums" value={r.pct} onChange={(e) => edit(r.key, { pct: e.target.value })} />
            <span className="text-muted-foreground text-sm">%</span>
            <Button type="button" variant="ghost" size="icon" className="size-8" aria-label={`Remove line ${i + 1}`} disabled={rows.length === 1} onClick={() => onChange(rows.filter((x) => x.key !== r.key))}><X /></Button>
          </div>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" size="sm" disabled={rows.length >= max} onClick={() => onChange([...rows, mixRow()])}><Plus /> Add stock</Button>
        <Button type="button" variant="outline" size="sm" onClick={even}>Split evenly</Button>
        <span className={`text-sm tabular-nums ${total > 100.001 ? 'text-negative' : 'text-muted-foreground'}`} data-testid="mix-total">
          {pct(total)}% invested{total < 99.995 ? `, ${pct(100 - total)}% ${rest}` : ''}
        </span>
      </div>
    </div>
  )
}
