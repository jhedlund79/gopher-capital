import { CircleCheck, CircleDashed, CircleX, Loader2, LockOpen, Plus, ShieldOff, TriangleAlert, Zap } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { CompareChart, type CompareSeries } from '@/components/CompareChart'
import { Disclaimer } from '@/components/Disclaimer'
import { Field, FormDialog } from '@/components/FormDialog'
import { friendlyError } from '@/components/LoadState'
import { MixRows } from '@/components/MixRows'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useKept } from '@/hooks/useKept'
import { usePolling } from '@/hooks/usePolling'
import { ago, longDay, num, shares, signedPct, tone, usd } from '@/lib/format'
import { mixRow, mixText, rowsOf, toMix, type MixRow } from '@/lib/mix'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { need } from '@/lib/utils'
import { acceptAccount, armMonthly, buyMonth, disarmMonthly, getMonthly, removePlan, savePlan, sellHolding } from '@/services/autoinvest'
import type { LiveEventType } from '@/types/api'
import type { MonthlyPlan, MonthlyPlanView, MonthlyView } from '@/types/autoinvest'

const NO_EVENTS: readonly LiveEventType[] = []
const errText = (e: unknown) => friendlyError(e instanceof Error ? e.message : String(e))
const month = (period: string) => new Date(`${period}-15T12:00:00Z`).toLocaleDateString('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' })

type Act = (run: () => Promise<MonthlyView>) => Promise<void>

/** Which money it uses, in one badge. */
function ModeTag({ v }: { v: MonthlyView }) {
  const [label, hot] = v.mode === 'off' ? ['NOT CONNECTED', false] : v.mode === 'paper' ? ['PAPER', false] : v.dry_run ? ['DRY RUN', false] : v.lock.armed ? ['REAL MONEY ARMED', true] : ['LOCKED', false]
  return <Badge variant={hot ? 'destructive' : 'outline'} className="font-mono text-[11px] tracking-wider" data-testid="monthly-mode">{label}</Badge>
}

const money = (v: MonthlyView) => (v.mode === 'live' ? 'real money' : 'virtual money')

/** The plan's next month no longer fits in the total limit. A purchase that is still running does. */
const limitReached = (v: MonthlyView, p: MonthlyPlanView) =>
  !v.purchases.some((x) => !x.done) && v.totals.cost_cents + p.amount_cents > v.limit_cents

function nextLine(v: MonthlyView, p: MonthlyPlanView): string {
  if (!p.on) return 'Paused. Nothing is bought until you switch it on.'
  if (v.mode === 'off') return 'Saved. It starts once an Alpaca account is connected.'
  if (v.blocked) return ''
  if (p.waiting) return p.waiting
  if (limitReached(v, p)) return `Nothing more is bought: ${usd(v.totals.cost_cents)} is invested, and another ${usd(p.amount_cents)} would pass your total limit of ${usd(v.limit_cents)}. Raise the limit to go on.`
  if (p.next_date) return `Next purchase: ${longDay(p.next_date)}${v.dry_run ? ', logged and not sent' : ''}.`
  return ''
}

const cents = (s: string) => Math.round(num(s) * 100)
const planText = (p: MonthlyPlan) => `${usd(p.amount_cents)} a month in ${mixText(p.holdings)}`

/** The name a holding or purchase goes by; a removed plan keeps the one it had. */
const planName = (v: MonthlyView, id: number) =>
  v.plans.find((p) => p.id === id)?.name ?? v.purchases.find((p) => p.plan === id && p.plan_name)?.plan_name ?? (id ? `Plan ${id}` : 'No plan')

/** The first form of a name no other plan has. */
function freeName(v: MonthlyView, id: number, name: string): string {
  const taken = (n: string) => v.plans.some((p) => p.id !== id && p.name.toLowerCase() === n.toLowerCase())
  for (let i = 1; ; i++) {
    const n = i === 1 ? name : `${name} ${i}`
    if (!taken(n)) return n
  }
}

function otherMix(p: MonthlyPlan, rows: MixRow[]): boolean {
  const mix = rows.filter((r) => r.symbol.trim() || r.pct.trim()).map((r) => [r.symbol.trim().toUpperCase(), cents(r.pct)])
  return JSON.stringify(mix) !== JSON.stringify(p.holdings.map((h) => [h.symbol, h.weight_bps]))
}

/** Whether the form shows something else than the saved plan. */
function differs(p: MonthlyPlan, name: string, rows: MixRow[], amount: string, day: string, on: boolean): boolean {
  return otherMix(p, rows) || name.trim() !== p.name || cents(amount) !== p.amount_cents || Number(day) !== p.day || on !== p.on
}

function PlanForm({ v, plan: p, token, act, onSaved, onUnsaved, onCancel }: {
  v: MonthlyView
  plan: MonthlyPlan | null // null for a new one
  token: string
  act: Act
  onSaved: (text: string) => void
  onUnsaved: (yes: boolean) => void
  onCancel?: () => void
}) {
  const id = p?.id ?? 0
  const first = v.mixes.find((m) => m.id === 'sp500')
  const [from, setFrom] = useState(() => (p ? v.mixes.find((m) => mixText(m.holdings) === mixText(p.holdings))?.id ?? 'own' : first?.id ?? 'own'))
  const [name, setName] = useState(() => p?.name ?? freeName(v, 0, first?.name ?? 'My own mix'))
  const [named, setNamed] = useState(!!p) // typed by hand: choosing a mix leaves it
  const [rows, setRows] = useState(() => rowsOf(p?.holdings ?? first?.holdings ?? []))
  const [amount, setAmount] = useState(String((p?.amount_cents ?? 10_000) / 100))
  const [limit, setLimit] = useState(String((v.limit_cents || 100_000) / 100))
  const [day, setDay] = useState(String(p?.day ?? 1))
  const [on, setOn] = useState(p?.on ?? true)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const mix = v.mixes.find((m) => m.id === from)
  const own = (r: MixRow[]) => {
    setRows(r)
    setFrom('own')
    if (!named) setName(freeName(v, id, 'My own mix'))
  }
  const choose = (next: string) => {
    const m = v.mixes.find((x) => x.id === next)
    if (!m) return own([mixRow()])
    setFrom(next)
    setRows(rowsOf(m.holdings))
    if (!named) setName(freeName(v, id, m.name))
  }
  const unsaved = !p || differs(p, name, rows, amount, day, on) || cents(limit) !== v.limit_cents
  useEffect(() => onUnsaved(unsaved), [unsaved, onUnsaved])
  const others = v.plans.filter((x) => x.id !== id && x.on).reduce((s, x) => s + x.amount_cents, 0)
  const all = others + (on ? cents(amount) : 0)
  const save = async () => {
    setBusy(true)
    setProblem('')
    try {
      const holdings = toMix(rows)
      need(name.trim() !== '', 'Give the plan a name.')
      need(holdings.length > 0, 'Enter at least one fund or stock.')
      need(cents(amount) >= 100, 'Enter how much to invest each month.')
      need(cents(limit) >= cents(amount), 'The limit must be at least the monthly amount.')
      const next = { id, name: name.trim(), holdings, amount_cents: cents(amount), day: Number(day), on }
      await act(() => savePlan(next, cents(limit), token))
      onSaved(`Saved: ${next.name}, ${planText(next)}.`)
    } catch (e) {
      setProblem(errText(e))
      setBusy(false)
    }
  }
  return (
    <Card data-testid="monthly-plan">
      <CardHeader>
        <CardTitle>{p ? `Edit ${p.name}` : 'New plan'}</CardTitle>
        <CardDescription>The money goes to whatever is furthest below its share, so the mix is kept without selling. The app never sells by itself.</CardDescription>
      </CardHeader>
      <CardContent>
        <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); void save() }}>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
            <Field id="m-from" label="What to buy">
              <Select value={from} onValueChange={choose}>
                <SelectTrigger id="m-from" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="own">My own mix</SelectItem>
                  {v.mixes.map((m) => <SelectItem key={m.id} value={m.id}>{m.name}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field id="m-name" label="Plan name"><Input id="m-name" autoComplete="off" maxLength={40} value={name} onChange={(e) => { setName(e.target.value); setNamed(true) }} /></Field>
            <Field id="m-amount" label="Every month ($)"><Input id="m-amount" inputMode="decimal" autoComplete="off" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
            <Field id="m-day" label="Day of the month" hint="Or the next trading day.">
              <Select value={day} onValueChange={setDay}>
                <SelectTrigger id="m-day" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>{Array.from({ length: 28 }, (_, i) => String(i + 1)).map((d) => <SelectItem key={d} value={d}>{d}</SelectItem>)}</SelectContent>
              </Select>
            </Field>
            <Field id="m-limit" label="Total limit ($)" hint="For all plans and all months together."><Input id="m-limit" inputMode="decimal" autoComplete="off" value={limit} onChange={(e) => setLimit(e.target.value)} /></Field>
          </div>
          {mix && <p className="text-muted-foreground text-sm">{mix.description} An example, not advice.</p>}
          <MixRows rows={rows} onChange={own} max={10} rest="still to give out" />
          <label className="flex items-center gap-2 text-sm"><Switch checked={on} onCheckedChange={setOn} aria-label="Buy every month" /> Buy every month</label>
          {all > cents(limit) && others > 0 && (
            <p className="text-warning text-sm">Your plans together buy for {usd(all)} a month. The total limit must be at least that.</p>
          )}
          {all > 0 && all <= cents(limit) && cents(limit) < 2 * all && (
            <p className="text-warning text-sm">The total limit covers one month only. After that nothing more is bought until you raise it.</p>
          )}
          {v.lock.armed && (!p || otherMix(p, rows) || cents(amount) > p.amount_cents || cents(limit) > v.limit_cents) && (
            <p className="text-xs">A new plan, another mix, or a higher amount or limit disarms. You arm again with the new amounts.</p>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" disabled={!token || busy}>{busy && <Loader2 className="animate-spin" />} Save plan</Button>
            {onCancel && <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>}
            {problem ? <p className="text-negative text-sm" role="alert">Not saved: {problem}</p>
              : unsaved && p ? <p className="text-warning text-sm" role="status">Not saved yet. The saved plan is still {planText(p)}.</p> : null}
          </div>
        </form>
      </CardContent>
    </Card>
  )
}

function PlansCard({ v, token, editing, unsaved, saved, onAdd, onEdit, onBuy, onRemove }: {
  v: MonthlyView
  token: string
  editing: number | null
  unsaved: boolean
  saved: string
  onAdd: () => void
  onEdit: (id: number) => void
  onBuy: (p: MonthlyPlanView) => void
  onRemove: (p: MonthlyPlanView) => void
}) {
  return (
    <Card data-testid="monthly-plans">
      <CardHeader>
        <CardTitle>Your plans</CardTitle>
        <CardDescription>
          Up to {usd(v.limit_cents)} in total for all plans, {usd(v.totals.cost_cents)} invested.
          {v.mode !== 'off' && v.blocked && <span className="text-warning block">Nothing is bought now: {v.blocked}.</span>}
        </CardDescription>
        <CardAction><Button variant="outline" disabled={editing === 0} onClick={onAdd}><Plus /> Add plan</Button></CardAction>
      </CardHeader>
      <CardContent className="space-y-3">
        {v.plans.map((p) => {
          const changing = unsaved && editing === p.id
          return (
            <div key={p.id} className="space-y-1.5 rounded-lg border p-4" data-testid="monthly-plan-row">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="font-medium">{p.name}</h3>
                {!p.on && <Badge variant="outline">Paused</Badge>}
                <div className="ml-auto flex flex-wrap gap-1">
                  <Button variant="outline" size="sm" disabled={!token || !v.market_open || !!v.blocked || !v.connected || !p.on || p.month_bought || changing} onClick={() => onBuy(p)}
                    title={!v.market_open ? 'Works while the market is open' : p.month_bought ? 'This month was already bought' : changing ? 'Save the plan first' : undefined}><Zap /> Buy now</Button>
                  <Button variant="ghost" size="sm" disabled={editing === p.id} onClick={() => onEdit(p.id)}>Edit</Button>
                  {!v.holdings.some((h) => h.plan === p.id) && <Button variant="ghost" size="sm" disabled={!token} onClick={() => onRemove(p)}>Remove</Button>}
                </div>
              </div>
              <p className="text-sm">{planText(p)}, on day {p.day}{p.cost_cents > 0 && <span className="text-muted-foreground"> · {usd(p.value_cents)} now, {usd(p.cost_cents)} paid</span>}</p>
              {changing && <p className="text-warning text-sm">The form below has changes that are not saved. Save them before you buy.</p>}
              {nextLine(v, p) && <p className="text-muted-foreground text-sm">{nextLine(v, p)}</p>}
              {p.test && (
                <p className="text-muted-foreground text-xs" data-testid="monthly-test">
                  Past prices, {longDay(p.test.from)} to {longDay(p.test.to)}: {signedPct(p.test.per_year)} a year, worst drop {(p.test.worst_drop * 100).toFixed(0)}%. {v.benchmark}: {signedPct(p.test.benchmark_per_year)}, worst drop {(p.test.benchmark_worst_drop * 100).toFixed(0)}%. A drop like that can happen again.
                </p>
              )}
            </div>
          )
        })}
        {saved && <p className="text-muted-foreground text-sm" role="status">{saved}</p>}
      </CardContent>
    </Card>
  )
}

const SETUP: Record<MonthlyView['mode'], string> = {
  off: 'To try it with virtual money, open a second paper account at Alpaca, put its keys in .env as AUTOINVEST_PAPER_KEY_ID and AUTOINVEST_PAPER_SECRET_KEY, set AUTOINVEST_MODE=paper and restart. It needs its own account, because the trading run stops when it finds stocks it did not buy.',
  paper: 'Orders go to a separate Alpaca paper account. When a month has been bought here, real money can be set up.',
  live: 'Real purchases need the switch in .env, your typed phrase and everything below. The kill switch stops purchases, but it does not sell these holdings.',
}

function LockCard({ v, token, unsaved, act, onArm }: { v: MonthlyView; token: string; unsaved: boolean; act: Act; onArm: () => void }) {
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const disarm = async () => {
    setBusy(true)
    setMsg('')
    await act(() => disarmMonthly(token)).catch((e: unknown) => setMsg(errText(e)))
    setBusy(false)
  }
  return (
    <Card data-testid="monthly-lock" className={v.mode === 'live' && v.lock.armed ? 'border-negative border-2' : ''}>
      <CardHeader>
        <CardTitle>Account and lock</CardTitle>
        <CardDescription>{SETUP[v.mode]}</CardDescription>
        <CardAction><ModeTag v={v} /></CardAction>
      </CardHeader>
      {(v.mode === 'live' || v.error) && (
        <CardContent className="space-y-4">
          {v.error && (
            <Alert variant="destructive"><CircleX /><AlertTitle>The Alpaca account is not connected</AlertTitle><AlertDescription>{v.error}</AlertDescription></Alert>
          )}
          {v.mode === 'live' && (
            <>
              <ul className="space-y-2" data-testid="monthly-requirements">
                {v.requirements.map((r) => (
                  <li key={r.title} className="flex gap-2.5 text-sm">
                    {r.met ? <CircleCheck className="text-positive mt-0.5 size-4 shrink-0" aria-label="Met" /> : <CircleDashed className="text-muted-foreground mt-0.5 size-4 shrink-0" aria-label="Not met" />}
                    <span className="min-w-0"><span className="font-medium">{r.title}</span> <span className="text-muted-foreground break-words">{r.detail}</span></span>
                  </li>
                ))}
              </ul>
              <div className="flex flex-wrap items-center gap-3">
                {v.lock.armed ? (
                  <Button variant="outline" disabled={!token || busy} onClick={() => void disarm()}>{busy ? <Loader2 className="animate-spin" /> : <ShieldOff />} Disarm</Button>
                ) : (
                  <Button variant="destructive-outline" disabled={!token || !v.can_arm || unsaved} onClick={onArm}><LockOpen /> Arm with real money</Button>
                )}
                <p className="text-muted-foreground text-xs">
                  {v.lock.armed ? `Armed ${ago(v.lock.armed_at)}.` : v.lock.disarmed_at ? `Disarmed ${ago(v.lock.disarmed_at)}: ${v.lock.disarm_reason ?? ''}` : 'Never armed.'}
                </p>
              </div>
              {msg && <p className="text-negative text-sm" role="alert">{msg}</p>}
            </>
          )}
        </CardContent>
      )}
    </Card>
  )
}

function PlanList({ plans }: { plans: MonthlyPlan[] }) {
  return (
    <ul className="divide-border divide-y rounded-md border text-sm" data-testid="monthly-arm-list">
      {plans.map((p) => <li key={p.id} className="px-3 py-2"><span className="font-medium">{p.name}</span>{!p.on && ' (paused)'}: {planText(p)}</li>)}
    </ul>
  )
}

function ArmDialog({ shown, token, act, onClose }: { shown: MonthlyView; token: string; act: Act; onClose: () => void }) {
  const [typed, setTyped] = useState('')
  return (
    <FormDialog title="Buy with real money?" submit="Arm with real money" onClose={onClose}
      description={`The app will buy these plans from your Alpaca account, up to ${usd(shown.limit_cents)} in total. It never sells by itself, also not when prices fall.`}
      onSubmit={async () => {
        need(typed.trim().split(/\s+/).join(' ') === shown.phrase, 'Type the phrase exactly as shown.')
        await act(() => armMonthly(typed, shown.plans, token))
      }}>
      <PlanList plans={shown.plans} />
      <Field id="m-phrase" label={`Type: ${shown.phrase ?? ''}`}><Input id="m-phrase" autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} /></Field>
    </FormDialog>
  )
}

function Results({ v, token, onSell }: { v: MonthlyView; token: string; onSell: (plan: number, symbol: string) => void }) {
  const t = v.totals
  const series = useMemo<CompareSeries[]>(() => {
    const at = (d: string) => `${d}T21:00:00Z`
    return [
      { key: 'own', label: 'Your holdings', points: v.points.map((p) => ({ time: at(p.date), equity_cents: p.value_cents })) },
      { key: 'bench', label: `Same money in ${v.benchmark}`, points: v.points.map((p) => ({ time: at(p.date), equity_cents: p.benchmark_cents })), benchmark: true },
    ]
  }, [v.points, v.benchmark])
  const selling = (plan: number, s: string) => v.orders.some((o) => o.open && o.side === 'sell' && o.plan === plan && o.symbol === s)
  const several = new Set([...v.plans.map((p) => p.id), ...v.holdings.map((h) => h.plan), ...v.purchases.map((p) => p.plan)]).size > 1
  return (
    <Card data-testid="monthly-results">
      <CardHeader>
        <CardTitle>Holdings</CardTitle>
        <CardDescription>What all plans bought, next to the same money in {v.benchmark}.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <KpiGroup className="sm:grid-cols-4">
          <Kpi label="Value" value={usd(t.value_cents)} sub={`${usd(t.cost_cents)} paid`} />
          <Kpi label="Gain or loss" value={<Pnl cents={t.gain_cents} />} sub={t.cost_cents ? signedPct(t.return) : undefined} />
          <Kpi label={`Same money in ${v.benchmark}`} value={t.cost_cents ? signedPct(t.benchmark_return) : '—'} sub={t.cost_cents ? usd(t.benchmark_cents) : undefined} />
          <Kpi label="Cash at Alpaca" value={v.connected ? usd(v.cash_cents) : '—'} sub={t.realized_cents ? `${usd(t.realized_cents, true)} from sales` : undefined} />
        </KpiGroup>
        {v.points.length > 1 && <CompareChart series={series} height={260} />}
        {v.holdings.length === 0 ? <Empty>Nothing bought yet.</Empty> : (
          <Table data-testid="monthly-holdings">
            <TableHeader><TableRow><TableHead>Holding</TableHead>{several && <TableHead>Plan</TableHead>}<TableHead className="hidden text-right sm:table-cell">Shares</TableHead><TableHead className="text-right">Value</TableHead><TableHead className="text-right">Result</TableHead><TableHead /></TableRow></TableHeader>
            <TableBody>
              {v.holdings.map((h) => (
                <TableRow key={`${h.plan} ${h.symbol}`}>
                  <TableCell className="font-mono font-semibold">{h.symbol}</TableCell>
                  {several && <TableCell className="text-muted-foreground whitespace-normal">{planName(v, h.plan)}</TableCell>}
                  <TableCell className="hidden text-right tabular-nums sm:table-cell">{shares(h.qty)}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(h.value_cents)}</TableCell>
                  <TableCell className={`text-right tabular-nums ${tone(h.value_cents - h.cost_cents)}`}>{h.cost_cents > 0 ? signedPct(h.value_cents / h.cost_cents - 1) : '—'}</TableCell>
                  <TableCell className="text-right">
                    <Button variant="ghost" size="sm" disabled={!token || !v.market_open || v.dry_run || selling(h.plan, h.symbol)} onClick={() => onSell(h.plan, h.symbol)}>{selling(h.plan, h.symbol) ? 'Selling' : 'Sell'}</Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {v.purchases.length > 0 && (
          <Table data-testid="monthly-purchases">
            <TableHeader><TableRow><TableHead>Month</TableHead>{several && <TableHead>Plan</TableHead>}<TableHead>Bought</TableHead><TableHead className="text-right">Planned</TableHead><TableHead className="text-right">Paid</TableHead></TableRow></TableHeader>
            <TableBody>
              {v.purchases.map((p) => (
                <TableRow key={`${p.plan} ${p.period}`}>
                  <TableCell>{month(p.period)}</TableCell>
                  {several && <TableCell className="text-muted-foreground whitespace-normal">{p.plan_name || planName(v, p.plan)}</TableCell>}
                  <TableCell className="whitespace-normal">{p.parts.map((x) => (
                    <span key={x.symbol} className="mr-3 inline-block"><span className="font-mono">{x.symbol}</span> <span className="text-muted-foreground">{x.spent_cents > 0 ? usd(x.spent_cents) : p.done ? 'not bought' : 'not bought yet'}</span></span>
                  ))}{p.parts.filter((x) => x.note && !x.spent_cents).map((x) => <span key={x.symbol} className="text-warning block text-xs">{x.symbol}: {x.note}</span>)}
                    {p.note && <span className="text-muted-foreground block text-xs">{p.note}</span>}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(p.amount_cents)}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(p.spent_cents)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {v.orders.filter((o) => o.note).slice(0, 5).map((o) => <p key={o.client_id} className="text-muted-foreground text-xs">{o.symbol} order not carried out: {o.note}</p>)}
        {v.dry_runs.length > 0 && (
          <div className="space-y-1.5" data-testid="monthly-dry-runs">
            <p className="text-sm font-medium">Dry-run orders (not sent)</p>
            {v.dry_runs.slice(0, 10).map((o) => <p key={`${o.at} ${o.plan} ${o.symbol}`} className="text-muted-foreground text-xs">{ago(o.at)}{several && `, ${planName(v, o.plan)}`}: {o.qty} {o.symbol} for at most {usd(o.limit_price_cents)} a share</p>)}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

/** Buying funds or mixes every month in their own Alpaca account (D-077, D-082). */
export function MonthlyInvestingPage() {
  const [n, setN] = useState(0)
  const [saved, setSaved] = useState('')
  const [edit, setEdit] = useState<number | null>(null) // 0 is a new plan
  const [unsaved, setUnsaved] = useState(false)
  const [token, setToken] = useApiToken()
  const [open, setOpen] = useState<{ kind: 'arm'; shown: MonthlyView } | { kind: 'buy' | 'remove'; plan: MonthlyPlanView } | { kind: 'accept' } | { kind: 'sell'; plan: number; symbol: string } | null>(null)
  const load = useCallback((sig: AbortSignal) => getMonthly(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const poll = usePolling(load, 15_000, NO_EVENTS)
  const { data, error } = useKept(poll)
  const latest = useRef(poll)
  useEffect(() => { latest.current = poll }, [poll])
  // What a change returned counts until a refresh after it succeeds.
  const [changed, setChanged] = useState<{ view: MonthlyView; after: typeof poll } | null>(null)
  if (changed && poll.kind === 'ready' && poll !== changed.after) setChanged(null)
  const v = changed && (poll.kind !== 'ready' || poll === changed.after) ? changed.view : data
  if (!v && !error) return <Skeleton className="h-96 w-full" />
  if (!v) return <Alert variant="destructive"><CircleX /><AlertTitle>Monthly investing unavailable</AlertTitle><AlertDescription>{friendlyError(error)}</AlertDescription></Alert>
  const t = tokenOf(token)
  const act: Act = async (run) => {
    try {
      const view = await run()
      setChanged({ view, after: latest.current })
      rememberManualToken(token)
    } finally {
      setN((x) => x + 1)
    }
  }
  const close = () => setOpen(null)
  const editing = v.plans.length === 0 ? 0 : edit !== null && (edit === 0 || v.plans.some((p) => p.id === edit)) ? edit : null
  const plan = v.plans.find((p) => p.id === editing) ?? null
  const stop = () => {
    setEdit(null)
    setUnsaved(false)
  }
  const start = (id: number) => {
    setSaved('')
    setEdit(id)
  }
  return (
    <div className="space-y-6">
      <Disclaimer title={v.mode === 'live' ? (v.lock.armed && !v.dry_run ? 'Real money: purchases are armed.' : 'Set up for real money, nothing is bought until you arm it.') : 'Virtual money until you switch to real money.'}>
        Buys funds or mixes with the same amounts every month and keeps them. No forecasts, no AI and no paid data feed. Funds can lose value for years. Dividends stay as cash and are left out of both results. Not financial advice.
      </Disclaimer>
      <ApiTokenField state={token} onChange={setToken} />
      {error && <Alert variant="destructive"><CircleX /><AlertTitle>Could not refresh</AlertTitle><AlertDescription>{friendlyError(error)}</AlertDescription></Alert>}
      {v.halted && (
        <Alert variant="destructive" data-testid="monthly-halted">
          <TriangleAlert />
          <AlertTitle>Stopped: the account does not hold what the app bought</AlertTitle>
          <AlertDescription>
            {v.problems.map((p) => <p key={p}>{p}</p>)}
            <p>This happens after a stock split, or when you bought or sold at Alpaca yourself. Check the account there first.</p>
            <Button variant="outline" size="sm" className="mt-2" disabled={!t} onClick={() => setOpen({ kind: 'accept' })}>Use the account as it is</Button>
          </AlertDescription>
        </Alert>
      )}
      <Results v={v} token={t} onSell={(from, symbol) => setOpen({ kind: 'sell', plan: from, symbol })} />
      {v.plans.length > 0 && (
        <PlansCard v={v} token={t} editing={editing} unsaved={unsaved} saved={saved} onAdd={() => start(0)} onEdit={start}
          onBuy={(p) => setOpen({ kind: 'buy', plan: p })} onRemove={(p) => setOpen({ kind: 'remove', plan: p })} />
      )}
      {editing !== null && (
        <PlanForm key={plan ? JSON.stringify([plan.id, plan.name, plan.holdings, plan.amount_cents, plan.day, plan.on, v.limit_cents]) : 'new'} v={v} plan={plan} token={t} act={act}
          onUnsaved={setUnsaved} onCancel={v.plans.length > 0 ? stop : undefined}
          onSaved={(text) => {
            setSaved(text)
            stop()
          }} />
      )}
      <LockCard v={v} token={t} unsaved={unsaved && editing !== null} act={act} onArm={() => setOpen({ kind: 'arm', shown: v })} />
      {open?.kind === 'arm' && <ArmDialog shown={open.shown} token={t} act={act} onClose={close} />}
      {open?.kind === 'buy' && (
        <FormDialog title={`Buy ${open.plan.name} now?`} submit={v.dry_run ? 'Log the orders' : 'Buy now'} onClose={close}
          description={v.dry_run ? 'Dry run: the orders are logged and not sent.' : `Buys for ${usd(open.plan.amount_cents)} with ${money(v)}. A plan buys once a month, so this replaces the scheduled purchase if it has not happened yet.`}
          onSubmit={() => act(() => buyMonth(open.plan, t))}>
          <ul className="divide-border divide-y rounded-md border text-sm" data-testid="monthly-buy-list">
            {open.plan.next_parts.map((x) => (
              <li key={x.symbol} className="flex justify-between px-3 py-2"><span className="font-mono font-semibold">{x.symbol}</span><span className="tabular-nums">about {usd(x.amount_cents)}</span></li>
            ))}
          </ul>
        </FormDialog>
      )}
      {open?.kind === 'sell' && (
        <FormDialog title={`Sell all ${open.symbol}?`} submit={`Sell ${open.symbol}`} onClose={close}
          description={`Sells everything ${planName(v, open.plan)} holds of ${open.symbol} at the market price, with ${money(v)}, and pauses that plan. This cannot be undone.${v.mode === 'live' ? ' A sale can mean tax.' : ''}`}
          onSubmit={() => act(() => sellHolding(open.plan, open.symbol, t))} />
      )}
      {open?.kind === 'remove' && (
        <FormDialog title={`Remove ${open.plan.name}?`} submit="Remove plan" onClose={close}
          description="It holds nothing, so nothing is sold. Its past purchases stay in the list."
          onSubmit={() => act(() => removePlan(open.plan.id, t))} />
      )}
      {open?.kind === 'accept' && (
        <FormDialog title="Use the account as it is?" submit="Use it" onClose={close}
          description="The app takes over what the Alpaca account holds now and goes on from there. If more was paid for it than the app knew, also by a reinvested dividend, this month counts as bought for every plan. Purchases then go on next month."
          onSubmit={() => act(() => acceptAccount(t))} />
      )}
    </div>
  )
}
