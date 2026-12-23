import { Loader2, RotateCcw, Save } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { human } from '@/lib/format'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { getStrategies, saveStrategyParams, setStrategyEnabled } from '@/services/api'
import type { StrategyInfo } from '@/types/api'

type Value = number | boolean | string

/** String parameters with a fixed set of values. */
const CHOICES: Record<string, { value: string; label: string }[]> = {
  stop_mode: [
    { value: 'range', label: 'Range low' },
    { value: 'atr', label: 'ATR multiple' },
  ],
}

/** Short hints for parameters whose unit is not obvious from the name. */
const HINTS: Record<string, Record<string, string>> = {
  orb: {
    range_minutes: 'minutes after the open',
    breakout_buffer_pct: 'fraction of price, 0.001 = 0.1%',
    volume_mult: '× today’s average bar volume',
    max_range_pct: 'fraction of price, 0 = no cap',
    stop_atr: 'used when stop is an ATR multiple',
    target_r: 'target = entry + R × risk',
    entry_cutoff_minutes: 'no entries after this, minutes after the open',
  },
  momentum: {
    momentum_min: 'fraction, 0.002 = 0.2%',
  },
}

/** Labels that human() would get wrong. */
const LABELS: Record<string, string> = { target_r: 'Target (R multiple)', breakout_buffer_pct: 'Breakout buffer', max_range_pct: 'Max range width', volume_mult: 'Volume multiple' }

const isEnabled = (s: StrategyInfo) => s.enabled ?? s.active

function ParamField({ k, v, def, hint, onChange }: { k: string; v: Value; def: Value | undefined; hint?: string; onChange: (v: Value) => void }) {
  const label = LABELS[k] ?? human(k)
  const id = `p-${k}`
  let field
  if (typeof v === 'boolean') {
    field = <div className="flex h-9 items-center"><Switch id={id} checked={v} onCheckedChange={onChange} /></div>
  } else if (CHOICES[k]) {
    field = (
      <Select value={String(v)} onValueChange={onChange}>
        <SelectTrigger id={id} className="h-9 w-full" aria-label={label}><SelectValue /></SelectTrigger>
        <SelectContent>
          {CHOICES[k].map((c) => <SelectItem key={c.value} value={c.value}>{c.label}</SelectItem>)}
        </SelectContent>
      </Select>
    )
  } else {
    field = <Input id={id} type="number" step="any" value={String(v)} onChange={(e) => onChange(e.target.value)} className="h-9 tabular-nums" />
  }
  const changed = def !== undefined && String(def) !== String(v)
  return (
    <div className="space-y-1">
      <Label htmlFor={id} className="text-xs">{label}</Label>
      {field}
      {(changed || hint) && (
        <p className="text-muted-foreground text-[11px] leading-4">{changed ? `default ${String(def)}` : hint}</p>
      )}
    </div>
  )
}

function StrategyCard({ st, token, canDisable, onChanged }: { st: StrategyInfo; token: TokenState; canDisable: boolean; onChanged: (s: StrategyInfo) => void }) {
  // The card is keyed by the params hash, so saved changes re-initialise it.
  const [form, setForm] = useState<Record<string, Value>>(() =>
    Object.fromEntries(Object.entries(st.params).map(([k, v]) => [k, typeof v === 'number' ? String(v) : v])))
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const typed = (k: string, v: Value): Value => (typeof st.params[k] === 'number' ? Number(v) : v)
  const changes = Object.fromEntries(Object.entries(form).map(([k, v]) => [k, typed(k, v)] as const).filter(([k, v]) => v !== st.params[k]))
  const dirty = Object.keys(changes).length > 0
  const on = isEnabled(st)

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    setBusy(true)
    setMsg('')
    try {
      await fn()
      rememberManualToken(token)
      const fresh = (await getStrategies()).strategies.find((x) => x.id === st.id)
      if (fresh) onChanged(fresh)
      setMsg(ok)
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const toggle = (next: boolean) =>
    act(() => setStrategyEnabled(st.id, next, tokenOf(token)), next ? 'Enabled. The next scan evaluates it.' : 'Disabled. Open positions keep their stops, targets and end-of-day exit.')

  return (
    <Card className={on ? undefined : 'bg-muted/30'}>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          {st.name}
          <Badge variant={on ? 'success' : 'outline'}>{on ? 'Enabled' : 'Off'}</Badge>
          {st.retired && <Badge variant="outline">Retired</Badge>}
          <Badge variant="outline" className="text-muted-foreground font-mono font-normal">v{st.version} · {st.params_hash?.slice(0, 8)}</Badge>
        </CardTitle>
        <CardDescription className="max-w-3xl">{st.description}</CardDescription>
        {st.retired && <p className="text-muted-foreground max-w-3xl text-sm">{st.retired} It can finish the paper run but can never use real money.</p>}
        <CardAction>
          <label className="flex items-center gap-2 text-sm" title={on && !canDisable ? 'At least one strategy must stay enabled' : undefined}>
            <span className="text-muted-foreground">Trade signals</span>
            <Switch checked={on} aria-label={`Enable ${st.name}`} disabled={busy || !tokenOf(token) || (on && !canDisable)} onCheckedChange={toggle} />
          </label>
        </CardAction>
      </CardHeader>
      <CardContent>
        <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
          {Object.entries(form).map(([k, v]) => (
            <ParamField key={k} k={k} v={v} def={st.defaults[k]} hint={HINTS[st.id]?.[k]} onChange={(nv) => (setForm({ ...form, [k]: nv }), setMsg(''))} />
          ))}
        </div>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
        <Button size="sm" disabled={!dirty || busy || !tokenOf(token)} onClick={() => act(() => saveStrategyParams(st.id, changes, tokenOf(token)), 'Saved. New signals use these parameters.')}>
          {busy ? <Loader2 className="animate-spin" /> : <Save />} Save
        </Button>
        <Button size="sm" variant="ghost" disabled={busy || !tokenOf(token) || JSON.stringify(st.params) === JSON.stringify(st.defaults)}
          onClick={() => act(() => saveStrategyParams(st.id, st.defaults, tokenOf(token)), 'Defaults restored.')}>
          <RotateCcw /> Restore defaults
        </Button>
        <span className="text-muted-foreground ml-auto text-xs">{msg || (dirty ? 'Unsaved changes' : '')}</span>
      </CardFooter>
    </Card>
  )
}

/**
 * Strategy settings: enable one or both built-in strategies and edit their
 * parameters. Every entry from any strategy goes through the same risk
 * engine (and AI review, when enabled).
 */
export function StrategySettings({ token, onSaved }: { token: TokenState; onSaved?: () => void }) {
  const [list, setList] = useState<StrategyInfo[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const ctrl = new AbortController()
    getStrategies(ctrl.signal).then((r) => setList(r.strategies), (e: unknown) => !ctrl.signal.aborted && setError(e instanceof Error ? e.message : String(e)))
    return () => ctrl.abort()
  }, [])
  const replace = useCallback((s: StrategyInfo) => {
    setList((cur) => cur?.map((x) => (x.id === s.id ? s : x)) ?? null)
    onSaved?.()
  }, [onSaved])
  if (error) return <p className="text-muted-foreground text-sm">Strategies unavailable: {error}</p>
  if (!list) return <Skeleton className="h-64" />
  const enabled = list.filter(isEnabled).length
  return (
    <section className="space-y-3" aria-labelledby="strategies-heading">
      <div>
        <h2 id="strategies-heading" className="text-base font-semibold tracking-tight">Strategies</h2>
        <p className="text-muted-foreground text-sm">
          {enabled} of {list.length} enabled. Enabled strategies are scanned together and their signals are tagged by strategy; every entry still passes the
          same risk engine, so two strategies never hold the same symbol at once. Changing parameters changes the signal fingerprint.
        </p>
      </div>
      {list.map((st) => (
        <StrategyCard key={`${st.id}|${st.params_hash ?? ''}`} st={st} token={token} canDisable={enabled > 1} onChanged={replace} />
      ))}
    </section>
  )
}
