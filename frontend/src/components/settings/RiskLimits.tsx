import type { ReactNode } from 'react'

import { Footer, SectionCard, useSaver, useSynced, type FormProps } from '@/components/settings/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { usd } from '@/lib/format'
import { tokenOf } from '@/lib/token'
import { resetSettings, saveSettings } from '@/services/api'
import type { ProtectionSettings, RiskSettings } from '@/types/api'

const riskFields: { key: keyof RiskSettings; label: string; money: boolean; help: string }[] = [
  { key: 'max_open_positions', label: 'Max open positions', money: false, help: 'Positions held at the same time' },
  { key: 'max_exposure_cents', label: 'Max total exposure', money: true, help: 'Most invested at once (≤ starting capital)' },
  { key: 'max_position_value_cents', label: 'Max position value', money: true, help: 'Largest single position' },
  { key: 'risk_per_trade_max_cents', label: 'Max risk per trade', money: true, help: 'Loss at the stop, hard cap' },
  { key: 'risk_per_trade_min_cents', label: 'Target risk per trade', money: true, help: 'Informational target' },
  { key: 'daily_loss_limit_cents', label: 'Daily loss shutdown', money: true, help: 'Halts entries for the day' },
  { key: 'max_trades_per_day', label: 'Max entries per day', money: false, help: 'New positions per day' },
]

export function RiskLimitsCard({ view, token, onSaved }: FormProps) {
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

export function ProtectionCard({ view, token, onSaved }: FormProps) {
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
