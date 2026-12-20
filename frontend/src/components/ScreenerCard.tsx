import { ChevronRight, Loader2, Play, RotateCcw, Save, ScanSearch } from 'lucide-react'
import { useCallback, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { ago, exchangeTime } from '@/lib/format'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { cn } from '@/lib/utils'
import { getScreener, resetSettings, runScreener, saveSettings } from '@/services/api'
import type { ScreenerConfig, ScreenerResult, ScreenerView, SettingsView } from '@/types/api'

const sources = [
  { v: 'most_active', label: 'Most active by volume', help: 'Liquid names with tight spreads' },
  { v: 'gainers', label: 'Top gainers', help: 'Biggest moves since the previous close' },
] as const

type Form = { enabled: boolean; max_picks: string; min_price: string; max_price: string; max_change_pct: string; sources: string[]; exclude: string }

// Older backends send no screener section: show it as off with the plan defaults.
const offDefaults: ScreenerConfig = { enabled: false, max_picks: 10, min_price: 5, max_price: 0, max_change_pct: 0, sources: ['most_active', 'gainers'], exclude: [] }

const toForm = (c: ScreenerConfig = offDefaults): Form => ({
  enabled: c.enabled,
  max_picks: String(c.max_picks),
  min_price: String(c.min_price),
  max_price: c.max_price ? String(c.max_price) : '',
  max_change_pct: c.max_change_pct ? String(c.max_change_pct) : '',
  sources: c.sources ?? [],
  exclude: (c.exclude ?? []).join(', '),
})

const fromForm = (f: Form): ScreenerConfig => ({
  enabled: f.enabled,
  max_picks: Math.round(Number(f.max_picks) || 0),
  min_price: Number(f.min_price) || 0,
  max_price: Number(f.max_price) || 0,
  max_change_pct: Number(f.max_change_pct) || 0,
  sources: sources.map((s) => s.v).filter((v) => f.sources.includes(v)),
  exclude: f.exclude.split(/[\s,]+/).map((x) => x.trim().toUpperCase()).filter(Boolean),
})

const same = (a: ScreenerConfig, b: ScreenerConfig) =>
  JSON.stringify({ ...a, sources: a.sources ?? [], exclude: a.exclude ?? [] }) === JSON.stringify({ ...b, sources: b.sources ?? [], exclude: b.exclude ?? [] })

const compact = (n?: number) => (n ? Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(n) : '—')
const phaseLabel: Record<ScreenerResult['phase'], string> = { premarket: 'Pre-market run', open: 'After-open run', manual: 'Manual run' }

function Picks({ res, today }: { res: ScreenerResult; today: boolean }) {
  const [showRejected, setShowRejected] = useState(false)
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm">
        <span className="font-medium">{today ? "Today's picks" : `Picks from ${res.date}`}</span>
        <span className="text-muted-foreground text-xs">
          {phaseLabel[res.phase]} · {exchangeTime(res.ran_at)} · {res.candidates} candidates screened
          {!today && ' · not used today'}
        </span>
      </div>
      {res.errors && res.errors.length > 0 && (
        <Alert><AlertDescription className="text-xs">{res.errors.join(' · ')}</AlertDescription></Alert>
      )}
      {res.picks.length === 0 ? (
        <p className="text-muted-foreground rounded-md border border-dashed px-4 py-6 text-center text-sm">No symbols passed the filters.</p>
      ) : (
        <div className="overflow-x-auto rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10 text-right">#</TableHead>
                <TableHead>Symbol</TableHead>
                <TableHead className="text-right">Price</TableHead>
                <TableHead className="text-right">Move</TableHead>
                <TableHead className="text-right">Volume</TableHead>
                <TableHead>Why it was picked</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {res.picks.map((p) => (
                <TableRow key={p.symbol}>
                  <TableCell className="text-muted-foreground text-right tabular-nums">{p.rank}</TableCell>
                  <TableCell className="font-mono font-medium">
                    <a href={`#/scanner?symbol=${p.symbol}`} className="hover:underline">{p.symbol}</a>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">${p.price.toFixed(2)}</TableCell>
                  <TableCell className={cn('text-right font-medium tabular-nums', p.percent_change != null && (p.percent_change >= 0 ? 'text-chart-up' : 'text-chart-down'))}>{p.percent_change != null ? `${p.percent_change >= 0 ? '+' : ''}${p.percent_change.toFixed(1)}%` : '—'}</TableCell>
                  <TableCell className="text-right tabular-nums">{compact(p.volume)}</TableCell>
                  <TableCell className="text-muted-foreground text-xs">{p.reasons.join(' · ')}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {res.rejected.length > 0 && (
        <div>
          <button type="button" onClick={() => setShowRejected(!showRejected)} aria-expanded={showRejected}
            className="text-muted-foreground hover:text-foreground flex items-center gap-1 text-xs">
            <ChevronRight className={`size-3.5 transition-transform ${showRejected ? 'rotate-90' : ''}`} />
            {res.rejected.length} skipped
          </button>
          {showRejected && (
            <ul className="mt-2 grid gap-x-6 gap-y-1 text-xs sm:grid-cols-2">
              {res.rejected.map((r) => (
                <li key={r.symbol} className="flex gap-2">
                  <span className="w-14 shrink-0 font-mono font-medium">{r.symbol}</span>
                  <span className="text-muted-foreground">{r.reason}</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}

/** Settings card for the daily pre-market screener. */
export function ScreenerCard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const [n, setN] = useState(0)
  const load = useCallback((s: AbortSignal) => getScreener(s), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const scr = usePolling(load, 60_000)
  const cfg = view.values.screener ?? offDefaults
  const [form, setForm] = useState<Form>(() => toForm(cfg))
  // Reset the form when saved settings arrive (adjusting state during render, not in an effect).
  const [seen, setSeen] = useState(cfg)
  if (seen !== cfg) {
    setSeen(cfg)
    setForm(toForm(cfg))
  }
  const [busy, setBusy] = useState<'' | 'save' | 'run'>('')
  const [msg, setMsg] = useState('')
  const next = fromForm(form)
  const dirty = !same(next, cfg)
  const t = tokenOf(token)

  const act = async (kind: 'save' | 'reset' | 'run') => {
    setBusy(kind === 'run' ? 'run' : 'save')
    setMsg('')
    try {
      if (kind === 'run') {
        const r = await runScreener(t)
        setMsg(r.result.picks.length ? `Added ${r.result.picks.map((p) => p.symbol).join(', ')}` : 'No new symbols passed the filters.')
      } else {
        const v = await (kind === 'save' ? saveSettings({ screener: next }, t) : resetSettings(['screener'], t))
        onSaved(v)
        setMsg('Saved. Applied immediately.')
      }
      rememberManualToken(token)
      setN((x) => x + 1)
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }
  const set = (patch: Partial<Form>) => (setForm({ ...form, ...patch }), setMsg(''))
  const data: ScreenerView | undefined = scr.kind === 'ready' ? scr.data : undefined
  const today = data?.last && data.universe.picks.length > 0
  const u = data?.universe

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ScanSearch className="size-4" /> Daily screener</CardTitle>
        <CardDescription>
          Adds the day's most active stocks and top gainers to the watchlist at about 9:20 ET (the previous session's leaders) and again at 9:50 ET (today's).
          Picks only widen what the strategy scans: every entry still needs a strategy signal and passes the risk engine.
        </CardDescription>
        <CardAction>
          {data && !data.available ? (
            <Badge variant="outline">Needs Alpaca keys</Badge>
          ) : data && !cfg.enabled ? (
            <Badge variant="outline">Off</Badge>
          ) : data?.next_run ? (
            <Badge variant="outline">Next run {data.next_run}</Badge>
          ) : null}
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-6">
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          <div className="space-y-4">
            <label className="flex items-start gap-3 rounded-lg border p-3">
              <Switch checked={form.enabled} onCheckedChange={(c) => set({ enabled: c })} aria-label="Screener enabled" />
              <span className="space-y-0.5">
                <span className="block text-sm font-medium">Screen the market every trading day</span>
                <span className="text-muted-foreground block text-xs">When off, only your watchlist is scanned.</span>
              </span>
            </label>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <Field id="scr-picks" label="Max picks" value={form.max_picks} onChange={(v) => set({ max_picks: v })} help="0–25 a day" step={1} />
              <Field id="scr-min" label="Min price" value={form.min_price} onChange={(v) => set({ min_price: v })} help="Skip penny stocks" prefix="$" />
              <Field id="scr-max" label="Max price" value={form.max_price} onChange={(v) => set({ max_price: v })} help="Blank = none" prefix="$" />
              <Field id="scr-move" label="Max move" value={form.max_change_pct} onChange={(v) => set({ max_change_pct: v })} help="% from prior close" suffix="%" />
            </div>
          </div>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label>Sources</Label>
              {sources.map((s) => (
                <label key={s.v} className="flex items-center gap-2 text-sm">
                  <Checkbox checked={form.sources.includes(s.v)}
                    onCheckedChange={(c) => set({ sources: c === true ? [...form.sources, s.v] : form.sources.filter((x) => x !== s.v) })} />
                  {s.label}
                  <span className="text-muted-foreground text-xs">· {s.help}</span>
                </label>
              ))}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="scr-exclude">Never pick</Label>
              <Input id="scr-exclude" value={form.exclude} onChange={(e) => set({ exclude: e.target.value })} placeholder="e.g. TQQQ, SOXL, GME" className="font-mono" />
              <p className="text-muted-foreground text-xs">Leveraged ETFs and meme stocks often top the volume list; exclude any you don't want traded.</p>
            </div>
          </div>
        </div>

        <div className="space-y-3 border-t pt-5">
          {u && (
            <p className="text-muted-foreground text-xs">
              Scanning <span className="text-foreground font-medium tabular-nums">{u.effective.length}</span> symbols: {u.pinned.length} on the watchlist
              {u.picks.length > 0 && `, ${u.picks.length} from today's screen`}
              {u.positions.filter((p) => !u.pinned.includes(p) && !u.picks.includes(p)).length > 0 && ', plus open positions'}.
            </p>
          )}
          {scr.kind === 'loading' && <Skeleton className="h-32" />}
          {scr.kind === 'error' && <Alert variant="destructive"><AlertDescription>{scr.message}</AlertDescription></Alert>}
          {data?.last ? (
            <Picks res={data.last} today={!!today} />
          ) : data ? (
            <p className="text-muted-foreground rounded-md border border-dashed px-4 py-6 text-center text-sm">
              {data.available ? 'The screener has not run yet. It runs automatically before the open, or run it now.' : 'Add your Alpaca paper keys to .env to use the screener.'}
            </p>
          ) : null}
          {data?.last && <p className="text-muted-foreground text-[11px]">Screener data as of {ago(data.last.data_as_of ?? data.last.ran_at)}. Before the open the lists still show the previous session.</p>}
        </div>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
        <Button size="sm" onClick={() => act('save')} disabled={!dirty || !!busy || !t}>
          {busy === 'save' ? <Loader2 className="animate-spin" /> : <Save />} Save
        </Button>
        <Button size="sm" variant="outline" onClick={() => act('run')} disabled={!!busy || !t || dirty || !cfg.enabled || !data?.available || data.running}>
          {busy === 'run' ? <Loader2 className="animate-spin" /> : <Play />} Run now
        </Button>
        {view.overridden.screener && (
          <Button size="sm" variant="ghost" onClick={() => act('reset')} disabled={!!busy || !t}><RotateCcw /> Reset to .env</Button>
        )}
        <span className="text-muted-foreground ml-auto text-xs">{msg || (dirty ? 'Unsaved changes' : view.overridden.screener ? 'Changed from .env' : 'Using .env values')}</span>
      </CardFooter>
    </Card>
  )
}

function Field({ id, label, value, onChange, help, prefix, suffix, step = 0.5 }: {
  id: string; label: string; value: string; onChange: (v: string) => void; help: string; prefix?: string; suffix?: string; step?: number
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="relative">
        {prefix && <span className="text-muted-foreground pointer-events-none absolute top-2 left-2.5 text-sm">{prefix}</span>}
        <Input id={id} type="number" inputMode="decimal" min={0} step={step} value={value} onChange={(e) => onChange(e.target.value)}
          className={`tabular-nums ${prefix ? 'pl-6' : ''} ${suffix ? 'pr-7' : ''}`} />
        {suffix && <span className="text-muted-foreground pointer-events-none absolute top-2 right-2.5 text-sm">{suffix}</span>}
      </div>
      <p className="text-muted-foreground text-xs">{help}</p>
    </div>
  )
}
