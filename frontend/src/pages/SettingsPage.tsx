import { BellRing, Database, Download, Loader2, Plus, RotateCcw, Save, ShieldCheck, X } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useCallback, useEffect, useState, type ReactNode } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { ScreenerCard } from '@/components/ScreenerCard'
import { RiskProfilesCard } from '@/components/RiskProfiles'
import { MarketFiltersCard } from '@/components/MarketFiltersCard'
import { LiveReadinessCard } from '@/components/LiveReadinessCard'
import { LiveTradingCard } from '@/components/LiveTradingCard'
import { SafeguardsCard } from '@/components/SafeguardsCard'
import { OpsCard } from '@/components/OpsCard'
import { StrategySettings } from '@/components/StrategySettings'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { SetupCard } from '@/features/setup/SetupWizard'
import { usePolling } from '@/hooks/usePolling'
import { ago, human, usd } from '@/lib/format'
import { browserNotifyEnabled, browserNotifySupported, enableBrowserNotify } from '@/lib/notify'
import { useLiveEvent } from '@/hooks/useLiveEvents'
import { rememberManualToken, tokenOf, useApiToken, type TokenState } from '@/lib/token'
import {
  getAIStatus,
  getBackups,
  getSettings,
  resetSettings,
  runBackup,
  runBackupDrill,
  saveSettings,
  sendTestAlert,
} from '@/services/api'
import type { AIRuntime, AlertSettings, ProtectionSettings, RiskSettings, SettingsValues, SettingsView } from '@/types/api'

type Section = 'symbols' | 'risk' | 'ai' | 'alerts' | 'screener' | 'protection'

/** Save / reset footer shared by every section. */
function Footer({ dirty, busy, overridden, onSave, onReset, error, saved, token }: {
  dirty: boolean
  busy: boolean
  overridden?: boolean
  onSave: () => void
  onReset?: () => void
  error: string
  saved: boolean
  token: string
}) {
  return (
    <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
      <Button size="sm" onClick={onSave} disabled={!dirty || busy || !token}>
        {busy ? <Loader2 className="animate-spin" /> : <Save />} Save
      </Button>
      {onReset && overridden && (
        <Button size="sm" variant="ghost" onClick={onReset} disabled={busy || !token}>
          <RotateCcw /> Reset to .env
        </Button>
      )}
      <span className="text-muted-foreground ml-auto text-xs">
        {error ? <span className="text-foreground font-medium">{error}</span> : saved ? 'Saved. Applied immediately.' : dirty ? 'Unsaved changes' : overridden ? 'Changed from .env' : 'Using .env values'}
      </span>
    </CardFooter>
  )
}

function useSaver(token: TokenState, onSaved: (v: SettingsView) => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const run = async (fn: () => Promise<SettingsView>) => {
    setBusy(true)
    setError('')
    setSaved(false)
    try {
      const v = await fn()
      rememberManualToken(token)
      onSaved(v)
      setSaved(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, saved, run, clear: () => setSaved(false) }
}

function SectionCard({ title, desc, badge, children, footer }: { title: string; desc: ReactNode; badge?: ReactNode; children: ReactNode; footer?: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{desc}</CardDescription>
        {badge && <CardAction>{badge}</CardAction>}
      </CardHeader>
      <CardContent className="space-y-4">{children}</CardContent>
      {footer}
    </Card>
  )
}

/** Local form state that resets whenever the saved value changes (adjusted
 * during render rather than in an effect, so there is no extra render pass). */
function useSynced<S, T>(source: S, init: (s: S) => T): [T, (v: T) => void] {
  const [state, setState] = useState(() => init(source))
  const [seen, setSeen] = useState(source)
  if (seen !== source) {
    setSeen(source)
    setState(init(source))
  }
  return [state, setState]
}

function SymbolsCard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const [list, setList] = useSynced(view.values.symbols, (v) => v)
  const [add, setAdd] = useState('')
  const s = useSaver(token, onSaved)
  const dirty = list.join(',') !== view.values.symbols.join(',')
  const addSymbols = () => {
    const next = add.split(/[\s,]+/).map((x) => x.trim().toUpperCase()).filter((x) => x && !list.includes(x))
    if (next.length) setList([...list, ...next])
    setAdd('')
    s.clear()
  }
  return (
    <SectionCard title="Watchlist" desc={`Symbols always scanned and tradable (max ${view.bounds.MaxSymbols}), on top of the daily screener's picks. New symbols are backfilled right away.`}
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.symbols} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ symbols: list }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['symbols'], tokenOf(token)))} />}>
      <div className="flex flex-wrap gap-2" aria-label="Symbols">
        {list.map((sym) => (
          <Badge key={sym} variant="secondary" className="gap-1 py-1 pr-1 pl-2 font-mono text-xs">
            {sym}
            <button type="button" aria-label={`Remove ${sym}`} className="hover:bg-foreground/10 rounded p-0.5" onClick={() => (setList(list.filter((x) => x !== sym)), s.clear())}>
              <X className="size-3" />
            </button>
          </Badge>
        ))}
      </div>
      <form className="flex max-w-md gap-2" onSubmit={(e) => (e.preventDefault(), addSymbols())}>
        <Input value={add} onChange={(e) => setAdd(e.target.value)} placeholder="Add symbols, e.g. AVGO, COST" className="font-mono" aria-label="Add symbols" />
        <Button type="submit" variant="outline" disabled={!add.trim()}><Plus /> Add</Button>
      </form>
    </SectionCard>
  )
}

const riskFields: { key: keyof RiskSettings; label: string; money: boolean; help: string }[] = [
  { key: 'max_open_positions', label: 'Max open positions', money: false, help: 'Positions held at the same time' },
  { key: 'max_exposure_cents', label: 'Max total exposure', money: true, help: 'Most invested at once (≤ starting capital)' },
  { key: 'max_position_value_cents', label: 'Max position value', money: true, help: 'Largest single position' },
  { key: 'risk_per_trade_max_cents', label: 'Max risk per trade', money: true, help: 'Loss at the stop, hard cap' },
  { key: 'risk_per_trade_min_cents', label: 'Target risk per trade', money: true, help: 'Informational target' },
  { key: 'daily_loss_limit_cents', label: 'Daily loss shutdown', money: true, help: 'Halts entries for the day' },
  { key: 'max_trades_per_day', label: 'Max entries per day', money: false, help: 'New positions per day' },
]

function RiskCard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const toForm = (r: RiskSettings) => Object.fromEntries(riskFields.map((f) => [f.key, String(f.money ? r[f.key] / 100 : r[f.key])]))
  const [form, setForm] = useSynced(view.values.risk, toForm)
  const s = useSaver(token, onSaved)
  const parsed = Object.fromEntries(riskFields.map((f) => [f.key, f.money ? Math.round(Number(form[f.key]) * 100) : Math.round(Number(form[f.key]))])) as unknown as RiskSettings
  const dirty = riskFields.some((f) => parsed[f.key] !== view.values.risk[f.key])
  return (
    <SectionCard title="Risk limits" desc="Deterministic guardrails in front of every order. The AI can never change them. No leverage: exposure can't exceed the starting capital."
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.risk} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ risk: parsed }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['risk'], tokenOf(token)))} />}>
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {riskFields.map((f) => (
          <div key={f.key} className="space-y-1.5">
            <Label htmlFor={`risk-${f.key}`}>{f.label}</Label>
            <div className="relative">
              {f.money && <span className="text-muted-foreground pointer-events-none absolute top-2 left-2.5 text-sm">$</span>}
              <Input id={`risk-${f.key}`} type="number" inputMode="decimal" min={0} step={f.money ? 0.5 : 1} value={form[f.key]}
                onChange={(e) => (setForm({ ...form, [f.key]: e.target.value }), s.clear())} className={f.money ? 'pl-6 tabular-nums' : 'tabular-nums'} />
            </div>
            <p className="text-muted-foreground text-xs">
              {f.help}
              {view.defaults.risk[f.key] !== parsed[f.key] && ` · .env ${f.money ? usd(view.defaults.risk[f.key]) : view.defaults.risk[f.key]}`}
            </p>
          </div>
        ))}
      </div>
    </SectionCard>
  )
}

/** One protection rule: a switch, what it does, and its numbers. */
function ProtectionRule({ id, title, desc, on, onToggle, children }: { id: string; title: string; desc: string; on: boolean; onToggle: (on: boolean) => void; children: ReactNode }) {
  return (
    <div className="space-y-4 rounded-lg border p-4">
      <div className="flex items-start justify-between gap-4">
        <div className="space-y-1">
          <Label htmlFor={id}>{title}</Label>
          <p className="text-muted-foreground text-xs">{desc}</p>
        </div>
        <Switch id={id} checked={on} onCheckedChange={onToggle} />
      </div>
      <div className="grid gap-4 sm:grid-cols-2">{children}</div>
    </div>
  )
}

function ProtectionCard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const saved = view.values.protection
  const [form, setForm] = useSynced(saved, (p) => ({
    rising_stop: p.rising_stop, limit_similar: p.limit_similar,
    start: String(p.rising_stop_start_r), distance: String(p.rising_stop_distance_r), correlation: String(p.max_correlation),
  }))
  const s = useSaver(token, onSaved)
  const parsed: ProtectionSettings = {
    rising_stop: form.rising_stop, limit_similar: form.limit_similar,
    rising_stop_start_r: Number(form.start), rising_stop_distance_r: Number(form.distance), max_correlation: Number(form.correlation),
  }
  const dirty = (Object.keys(parsed) as (keyof ProtectionSettings)[]).some((k) => parsed[k] !== saved[k])
  const change = (p: Partial<typeof form>) => (setForm({ ...form, ...p }), s.clear())
  return (
    <SectionCard title="Trade protection" desc="Two optional rules, both off to start with. Test them first with Compare on the Backtesting page."
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.protection} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ protection: parsed }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['protection'], tokenOf(token)))} />}>
      <div className="grid gap-4 lg:grid-cols-2">
        <ProtectionRule id="prot-rising" title="Rising stop" on={form.rising_stop} onToggle={(v) => change({ rising_stop: v })}
          desc="Once a trade is in profit, its stop follows the price up and never moves down.">
          <div className="space-y-1.5">
            <Label htmlFor="prot-start">Start after a gain of</Label>
            <Input id="prot-start" type="number" inputMode="decimal" min={0.25} max={5} step={0.25} value={form.start} onChange={(e) => change({ start: e.target.value })} className="tabular-nums" />
            <p className="text-muted-foreground text-xs">Times the trade&apos;s first risk (entry price minus first stop)</p>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="prot-distance">Keep the stop below by</Label>
            <Input id="prot-distance" type="number" inputMode="decimal" min={0.25} max={5} step={0.25} value={form.distance} onChange={(e) => change({ distance: e.target.value })} className="tabular-nums" />
            <p className="text-muted-foreground text-xs">Times the first risk. Smaller locks in more, but sells sooner</p>
          </div>
        </ProtectionRule>
        <ProtectionRule id="prot-similar" title="Similar-stock limit" on={form.limit_similar} onToggle={(v) => change({ limit_similar: v })}
          desc="Skips a buy when the stock has been moving like one already held, so two positions are not one bet.">
          <div className="space-y-1.5">
            <Label htmlFor="prot-corr">Highest allowed correlation</Label>
            <Input id="prot-corr" type="number" inputMode="decimal" min={0.1} max={0.99} step={0.05} value={form.correlation} onChange={(e) => change({ correlation: e.target.value })} className="tabular-nums" />
            <p className="text-muted-foreground text-xs">1 = always move together, 0 = unrelated. Last 15 days</p>
          </div>
        </ProtectionRule>
      </div>
    </SectionCard>
  )
}

function AICard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const status = usePolling(getAIStatus, 60_000)
  const [ai, setAI] = useSynced<AIRuntime, AIRuntime>(view.values.ai, (v) => v)
  const s = useSaver(token, onSaved)
  const models = status.kind === 'ready' ? status.data.installed_models.map((m) => m.name) : []
  if (ai.model && !models.includes(ai.model)) models.unshift(ai.model)
  const dirty = JSON.stringify(ai) !== JSON.stringify(view.values.ai)
  const modes: { v: AIRuntime['mode']; label: string; help: string }[] = [
    { v: 'off', label: 'Off', help: 'Strategy only, no model calls' },
    { v: 'advisory', label: 'Advisory', help: 'Model reviews and records, never blocks' },
    { v: 'gate', label: 'Gate', help: 'Entries also need a confident BUY; AI can only veto' },
  ]
  return (
    <SectionCard title="Local AI" desc="Ollama on this computer. The model only reviews candidates; it never places orders or sees balances or keys."
      badge={status.kind === 'ready' && <Badge variant={status.data.reachable ? 'outline' : 'destructive'}>{status.data.reachable ? 'Ollama reachable' : 'Ollama offline'}</Badge>}
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.ai} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ ai }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['ai'], tokenOf(token)))} />}>
      <div className="space-y-2">
        <Label>Mode</Label>
        <ToggleGroup type="single" variant="outline" value={ai.mode} onValueChange={(v) => v && (setAI({ ...ai, mode: v as AIRuntime['mode'] }), s.clear())}>
          {modes.map((m) => (
            <ToggleGroupItem key={m.v} value={m.v} className="data-[state=on]:bg-foreground data-[state=on]:text-background px-4">{m.label}</ToggleGroupItem>
          ))}
        </ToggleGroup>
        <p className="text-muted-foreground text-xs">{modes.find((m) => m.v === ai.mode)?.help}</p>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-1.5">
          <Label>Model</Label>
          <Select value={ai.model || undefined} onValueChange={(v) => (setAI({ ...ai, model: v }), s.clear())}>
            <SelectTrigger className="w-full font-mono" aria-label="Model"><SelectValue placeholder="Choose an installed model" /></SelectTrigger>
            <SelectContent>
              {models.map((m) => <SelectItem key={m} value={m} className="font-mono">{m}</SelectItem>)}
            </SelectContent>
          </Select>
          <p className="text-muted-foreground text-xs">Install more with <code className="font-mono">ollama pull &lt;model&gt;</code>.</p>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="ai-conf">Gate threshold: {Math.round(ai.min_confidence * 100)}% confidence</Label>
          <input id="ai-conf" type="range" min={0.5} max={0.95} step={0.05} value={ai.min_confidence}
            onChange={(e) => (setAI({ ...ai, min_confidence: Number(e.target.value) }), s.clear())} className="accent-foreground w-full" />
          <p className="text-muted-foreground text-xs">A BUY below this is treated as a veto in gate mode.</p>
        </div>
      </div>
      <ShadowModelsField models={models.filter((m) => m !== ai.model)} value={ai.shadow_models ?? []}
        onChange={(v) => (setAI({ ...ai, shadow_models: v }), s.clear())} />
    </SectionCard>
  )
}

const MAX_SHADOW_MODELS = 3

/** Picks up to three installed models that review signals in shadow mode. */
function ShadowModelsField({ models, value, onChange }: { models: string[]; value: string[]; onChange: (v: string[]) => void }) {
  const all = [...new Set([...models, ...value])]
  const toggle = (m: string) => onChange(value.includes(m) ? value.filter((x) => x !== m) : [...value, m])
  return (
    <div className="space-y-2" role="group" aria-labelledby="shadow-models-label">
      <Label id="shadow-models-label">Shadow models <span className="text-muted-foreground font-normal">({value.length}/{MAX_SHADOW_MODELS})</span></Label>
      {all.length === 0 ? (
        <p className="text-muted-foreground text-xs">No other models installed. Pull one with <code className="font-mono">ollama pull &lt;model&gt;</code> to compare it.</p>
      ) : (
        <div className="flex flex-wrap gap-2">
          {all.map((m) => {
            const on = value.includes(m)
            return (
              <Button key={m} type="button" size="sm" variant={on ? 'default' : 'outline'} aria-pressed={on}
                disabled={!on && value.length >= MAX_SHADOW_MODELS} onClick={() => toggle(m)} className="font-mono text-xs">
                {m}
              </Button>
            )
          })}
        </div>
      )}
      <p className="text-muted-foreground text-xs">
        They review the same entry signals after each decision, in the background, and are scored on the <a className="underline underline-offset-4" href="#/ai-models">AI models</a> page.
        They never approve or block a trade. Each one adds load on Ollama.
      </p>
    </div>
  )
}

function AlertsCard({ view, token, onSaved }: { view: SettingsView; token: TokenState; onSaved: (v: SettingsView) => void }) {
  const [a, setA] = useSynced<AlertSettings, AlertSettings>(view.values.alerts, (v) => ({ ...v, events: v.events ?? [] }))
  const [browser, setBrowser] = useState(browserNotifyEnabled)
  const [test, setTest] = useState('')
  const s = useSaver(token, onSaved)
  const dirty = JSON.stringify({ ...a, events: a.events ?? [] }) !== JSON.stringify({ ...view.values.alerts, events: view.values.alerts.events ?? [] })
  const events = a.events ?? []
  const all = events.length === 0
  const toggle = (e: string, on: boolean) => {
    const cur = all ? view.alert_events : events
    const next = on ? [...cur, e] : cur.filter((x) => x !== e)
    setA({ ...a, events: next.length === view.alert_events.length ? [] : next })
    s.clear()
  }
  return (
    <SectionCard title="Alerts" desc="Trades, risk halts, stale data, AI outages and daily summaries. Alerts never include keys or account numbers."
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.alerts} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ alerts: a }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['alerts'], tokenOf(token)))} />}>
      <div className="grid items-start gap-4 md:grid-cols-3">
        <label className="flex items-start gap-3 rounded-lg border p-3">
          <Switch checked={a.desktop} onCheckedChange={(c) => (setA({ ...a, desktop: c }), s.clear())} aria-label="Mac notifications" />
          <span className="space-y-0.5">
            <span className="block text-sm font-medium">Mac notifications</span>
            <span className="text-muted-foreground block text-xs">On the computer running the server.</span>
          </span>
        </label>
        <label className="flex items-start gap-3 rounded-lg border p-3">
          <Switch checked={browser} disabled={!browserNotifySupported()} onCheckedChange={async (c) => setBrowser(await enableBrowserNotify(c))} aria-label="Browser notifications" />
          <span className="space-y-0.5">
            <span className="block text-sm font-medium">Browser notifications</span>
            <span className="text-muted-foreground block text-xs">While this dashboard is open. Saved in this browser only.</span>
          </span>
        </label>
        <div className="space-y-1.5 rounded-lg border p-3">
          <span className="block text-sm font-medium">Phone push (ntfy)</span>
          <Input value={a.ntfy_topic} onChange={(e) => (setA({ ...a, ntfy_topic: e.target.value }), s.clear())} placeholder="Topic, e.g. mt-7f3k9q2" className="h-8 font-mono text-xs" aria-label="ntfy topic" />
          <Input value={a.ntfy_server} onChange={(e) => (setA({ ...a, ntfy_server: e.target.value }), s.clear())} placeholder="https://ntfy.sh" className="h-8 font-mono text-xs" aria-label="ntfy server" />
          <p className="text-muted-foreground text-[11px]">Install the ntfy app and subscribe to the same topic. Use a hard-to-guess topic: anyone who knows it can read your alerts.</p>
        </div>
      </div>
      <div className="space-y-2">
        <Label>Send these</Label>
        <div className="flex flex-wrap gap-x-5 gap-y-2">
          {view.alert_events.map((e) => (
            <label key={e} className="flex items-center gap-2 text-sm">
              <Checkbox checked={all || events.includes(e)} onCheckedChange={(c) => toggle(e, c === true)} />
              {human(e)}
            </label>
          ))}
        </div>
      </div>
      <div className="flex items-center gap-3">
        <Button size="sm" variant="outline" disabled={!tokenOf(token)} onClick={async () => {
          try {
            await sendTestAlert(tokenOf(token))
            setTest('Test alert sent. Check the bell, your Mac and your phone.')
          } catch (e) {
            setTest(e instanceof Error ? e.message : String(e))
          }
        }}>
          <BellRing /> Send test alert
        </Button>
        <span className="text-muted-foreground text-xs">{test || (dirty ? 'Save first to test new settings.' : '')}</span>
      </div>
    </SectionCard>
  )
}

function BackupsCard({ token }: { token: TokenState }) {
  const [n, setN] = useState(0)
  const load = useCallback((s: AbortSignal) => getBackups(s), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const list = usePolling(load, 300_000)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  return (
    <SectionCard title="Backups and export" desc="A consistent copy of the database is saved every night after the close (BACKUP_DIR), copied off this Mac when BACKUP_OFFSITE_DIR is set, and restore-drilled. Exports are CSV.">
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="outline" disabled={busy || !tokenOf(token)} onClick={async () => {
          setBusy(true)
          try {
            const r = await runBackup(tokenOf(token))
            setMsg(`Saved ${r.backup.name}`)
            setN((x) => x + 1)
          } catch (e) {
            setMsg(e instanceof Error ? e.message : String(e))
          } finally {
            setBusy(false)
          }
        }}>
          {busy ? <Loader2 className="animate-spin" /> : <Database />} Back up now
        </Button>
        <Button size="sm" variant="outline" disabled={busy || !tokenOf(token)} onClick={async () => {
          setBusy(true)
          try {
            const d = await runBackupDrill(tokenOf(token))
            setMsg(d.ok ? `Restore drill passed: ${d.file} (${d.orders} orders, ${d.fills} fills)` : `Restore drill FAILED: ${d.detail ?? d.integrity}`)
          } catch (e) {
            setMsg(e instanceof Error ? e.message : String(e))
          } finally {
            setBusy(false)
          }
        }}>
          <ShieldCheck /> Restore drill
        </Button>
        {(['trades.csv', 'daily.csv', 'activity.csv'] as const).map((f) => (
          <Button key={f} size="sm" variant="ghost" asChild>
            <a href={`/api/v1/export/${f}`}><Download /> {f}</a>
          </Button>
        ))}
        <Button size="sm" variant="ghost" asChild title="Form 8949-style realized gains with estimated wash sales, for checking against the 1099-B">
          <a href={`/api/v1/export/tax.csv?year=${new Date().getFullYear()}`}><Download /> tax-{new Date().getFullYear()}.csv</a>
        </Button>
        {msg && <span className="text-muted-foreground self-center text-xs">{msg}</span>}
      </div>
      {list.kind === 'ready' && list.data.backups.length > 0 && (
        <ul className="divide-y rounded-md border text-sm">
          {list.data.backups.slice(0, 5).map((b) => (
            <li key={b.name} className="flex items-center justify-between px-3 py-2">
              <span className="font-mono text-xs">{b.name}</span>
              <span className="text-muted-foreground text-xs">{(b.size_bytes / 1e6).toFixed(1)} MB · {ago(b.created_at)}</span>
            </li>
          ))}
        </ul>
      )}
    </SectionCard>
  )
}

export function SettingsPage() {
  const [view, setView] = useState<SettingsView | null>(null)
  const [error, setError] = useState('')
  const [token, setToken] = useApiToken()
  // Bumped when a risk profile is applied (reload risk + strategy cards) or
  // when risk/strategy values are saved by hand (re-detect the profile).
  const [profileRev, setProfileRev] = useState(0)
  const [strategyRev, setStrategyRev] = useState(0)
  useEffect(() => {
    getSettings().then(setView, (e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, [])
  const onProfileApplied = () => {
    getSettings().then(setView, () => undefined)
    setStrategyRev((x) => x + 1)
  }
  // A profile applied elsewhere (header switch, command palette) reloads the cards here.
  useLiveEvent(['settings.changed'], (ev) => {
    if (ev.data?.profile && ev.data.origin !== 'settings-card') {
      onProfileApplied()
      setProfileRev((x) => x + 1)
    }
  })
  const onSaved = (v: SettingsView) => {
    setView(v)
    setProfileRev((x) => x + 1)
  }
  if (error) return <Alert variant="destructive"><AlertTitle>Settings unavailable</AlertTitle><AlertDescription>{friendlyError(error)}</AlertDescription></Alert>
  if (!view) return <Skeleton className="h-96 w-full" />
  return (
    <div className="space-y-6">
      <SetupCard />
      {token.kind !== 'auto' && <ApiTokenField state={token} onChange={setToken} />}
      <SymbolsCard view={view} token={token} onSaved={setView} />
      <ScreenerCard view={view} token={token} onSaved={setView} />
      <RiskProfilesCard token={token} version={profileRev} onApplied={onProfileApplied} />
      <RiskCard view={view} token={token} onSaved={onSaved} />
      <ProtectionCard view={view} token={token} onSaved={setView} />
      <MarketFiltersCard token={token} />
      <div className="grid items-start gap-6 xl:grid-cols-2">
        <AICard view={view} token={token} onSaved={setView} />
        <BackupsCard token={token} />
      </div>
      <StrategySettings key={strategyRev} token={token} onSaved={() => setProfileRev((x) => x + 1)} />
      <AlertsCard view={view} token={token} onSaved={setView} />
      <SafeguardsCard token={token} />
      <OpsCard />
      <LiveTradingCard token={token} />
      <LiveReadinessCard tradingMode={view.trading_mode} liveEnabled={view.live_trading_enabled} />
    </div>
  )
}
export type { Section, SettingsValues }
