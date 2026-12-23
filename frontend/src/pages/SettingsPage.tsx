import { BellRing, Database, Download, Loader2, Plus, ShieldCheck, X } from 'lucide-react'
import { friendlyError } from '@/components/LoadState'
import { useCallback, useState } from 'react'

import { HealthPanel } from '@/components/HealthPanel'
import { MarketPanel } from '@/components/MarketPanel'
import { PageTabs } from '@/components/PageTabs'
import { Footer, SectionCard, useSaver, useSettingsView, useSynced, type FormProps } from '@/components/settings/form'
import { ApiTokenField } from '@/components/ApiTokenField'
import { ScreenerCard } from '@/components/ScreenerCard'
import { OpsCard } from '@/components/OpsCard'
import { StrategySettings } from '@/components/StrategySettings'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { SetupCard } from '@/features/setup/SetupWizard'
import { usePolling } from '@/hooks/usePolling'
import { ago, human } from '@/lib/format'
import { cn } from '@/lib/utils'
import { browserNotifyEnabled, browserNotifySupported, enableBrowserNotify } from '@/lib/notify'
import { tokenOf, useApiToken, type TokenState } from '@/lib/token'
import {
  getAIStatus,
  getBackups,
  resetSettings,
  runBackup,
  runBackupDrill,
  saveSettings,
  sendTestAlert,
} from '@/services/api'
import type { AIRuntime, AlertSettings } from '@/types/api'

function SymbolsCard({ view, token, onSaved }: FormProps) {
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

function AICard({ view, token, onSaved }: FormProps) {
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
      badge={status.kind === 'ready' && <Badge variant={status.data.reachable ? 'outline' : 'danger'}>{status.data.reachable ? 'Ollama reachable' : 'Ollama offline'}</Badge>}
      footer={<Footer dirty={dirty} busy={s.busy} overridden={view.overridden.ai} error={s.error} saved={s.saved} token={tokenOf(token)}
        onSave={() => s.run(() => saveSettings({ ai }, tokenOf(token)))} onReset={() => s.run(() => resetSettings(['ai'], tokenOf(token)))} />}>
      <div className="space-y-2">
        <Label>Mode</Label>
        <ToggleGroup type="single" variant="outline" value={ai.mode} onValueChange={(v) => v && (setAI({ ...ai, mode: v as AIRuntime['mode'] }), s.clear())}>
          {modes.map((m) => (
            <ToggleGroupItem key={m.v} value={m.v} className="px-4">{m.label}</ToggleGroupItem>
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
              <Button key={m} type="button" size="sm" variant="outline" aria-pressed={on}
                disabled={!on && value.length >= MAX_SHADOW_MODELS} onClick={() => toggle(m)} className={cn('font-mono text-xs', on && 'border-info/60 bg-info/10 hover:bg-info/15 dark:border-info/60 dark:bg-info/10 dark:hover:bg-info/15')}>
                {m}
              </Button>
            )
          })}
        </div>
      )}
      <p className="text-muted-foreground text-xs">
        They review the same entry signals after each decision, in the background, and are scored on the <a className="underline underline-offset-4" href="#/ai?tab=models">Local AI</a> page.
        They never approve or block a trade. Each one adds load on Ollama.
      </p>
    </div>
  )
}

function AlertsCard({ view, token, onSaved }: FormProps) {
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
    <SectionCard title="Alerts" desc="Trades, risk halts, stale data and AI outages, and on trading days one summary of every running strategy after 5 PM New York time. Alerts never include keys or account numbers."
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
  const { view, setView, error, profileRev, announce } = useSettingsView()
  const [token, setToken] = useApiToken()
  if (error) return <Alert variant="destructive"><AlertTitle>Settings unavailable</AlertTitle><AlertDescription>{friendlyError(error)}</AlertDescription></Alert>
  if (!view) return <Skeleton className="h-96 w-full" />
  return (
    <div className="space-y-6">
      <ApiTokenField state={token} onChange={setToken} />
      <PageTabs
        tabs={[
          {
            value: 'stocks', label: 'Stocks', keep: true, content: (
              <>
                <SymbolsCard view={view} token={token} onSaved={setView} />
                <ScreenerCard view={view} token={token} onSaved={setView} />
              </>
            ),
          },
          { value: 'strategies', label: 'Strategies', keep: true, content: <StrategySettings key={profileRev} token={token} onSaved={() => announce(['strategy'])} /> },
          { value: 'ai', label: 'Local AI', keep: true, content: <AICard view={view} token={token} onSaved={setView} /> },
          { value: 'alerts', label: 'Alerts', keep: true, content: <AlertsCard view={view} token={token} onSaved={setView} /> },
          {
            value: 'system', label: 'System', content: (
              <>
                <SetupCard />
                <div className="grid gap-6 lg:grid-cols-2">
                  <HealthPanel />
                  <MarketPanel />
                </div>
                <OpsCard />
                <BackupsCard token={token} />
              </>
            ),
          },
        ]}
      />
    </div>
  )
}
