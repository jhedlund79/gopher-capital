import { CircleCheck, CircleDashed, CircleX, Loader2, LockOpen, ShieldOff, TriangleAlert, Zap } from 'lucide-react'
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
import { acceptAccount, armMonthly, buyMonth, disarmMonthly, getMonthly, savePlan, sellHolding } from '@/services/autoinvest'
import type { LiveEventType } from '@/types/api'
import type { MonthlyPart, MonthlyPlan, MonthlyView } from '@/types/autoinvest'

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

/** The next month no longer fits in the total limit. A purchase that is still running does. */
const limitReached = (v: MonthlyView) =>
  !!v.plan && !v.purchases.some((p) => !p.done) && v.totals.cost_cents + v.plan.amount_cents > v.plan.limit_cents

function nextLine(v: MonthlyView): string {
  if (!v.plan) return 'Save a plan to start.'
  if (!v.plan.on) return 'Paused. Nothing is bought until you switch the plan on.'
  if (v.mode === 'off') return 'The plan is saved. It starts once an Alpaca account is connected.'
  if (v.blocked) return `Nothing is bought now: ${v.blocked}.`
  if (v.waiting) return v.waiting
  if (limitReached(v)) return `Nothing more is bought: ${usd(v.totals.cost_cents)} is invested, and another ${usd(v.plan.amount_cents)} would pass your total limit of ${usd(v.plan.limit_cents)}. Raise the limit to go on.`
  if (v.next_date) return `Next purchase: ${longDay(v.next_date)}${v.dry_run ? ', logged and not sent' : ''}.`
  return ''
}

const cents = (s: string) => Math.round(num(s) * 100)
const planText = (p: MonthlyPlan) => `${usd(p.amount_cents)} a month in ${mixText(p.holdings)}`

/** Whether the form shows something else than the saved plan. */
function differs(p: MonthlyPlan, rows: MixRow[], amount: string, limit: string, day: string, on: boolean): boolean {
  const mix = rows.filter((r) => r.symbol.trim() || r.pct.trim()).map((r) => [r.symbol.trim().toUpperCase(), cents(r.pct)])
  return JSON.stringify(mix) !== JSON.stringify(p.holdings.map((h) => [h.symbol, h.weight_bps]))
    || cents(amount) !== p.amount_cents || cents(limit) !== p.limit_cents || Number(day) !== p.day || on !== p.on
}

function PlanCard({ v, token, act, saved, onSaved, onUnsaved }: {
  v: MonthlyView
  token: string
  act: Act
  saved: boolean
  onSaved: (yes: boolean) => void
  onUnsaved: (yes: boolean) => void
}) {
  const p = v.plan
  const [from, setFrom] = useState(() => (p ? v.mixes.find((m) => mixText(m.holdings) === mixText(p.holdings))?.id ?? 'own' : 'sp500'))
  const [rows, setRows] = useState(() => rowsOf(p?.holdings ?? v.mixes.find((m) => m.id === 'sp500')?.holdings ?? []))
  const [amount, setAmount] = useState(String((p?.amount_cents ?? 10_000) / 100))
  const [limit, setLimit] = useState(String((p?.limit_cents ?? 100_000) / 100))
  const [day, setDay] = useState(String(p?.day ?? 1))
  const [on, setOn] = useState(p?.on ?? true)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const mix = v.mixes.find((m) => m.id === from)
  const choose = (id: string) => {
    const m = v.mixes.find((x) => x.id === id)
    setFrom(id)
    setRows(m ? rowsOf(m.holdings) : [mixRow()])
  }
  const unsaved = !!p && differs(p, rows, amount, limit, day, on)
  useEffect(() => onUnsaved(unsaved), [unsaved, onUnsaved])
  const raised = v.lock.armed && p && (cents(amount) > p.amount_cents || cents(limit) > p.limit_cents)
  const save = async () => {
    setBusy(true)
    setProblem('')
    onSaved(false)
    try {
      const holdings = toMix(rows)
      need(holdings.length > 0, 'Enter at least one fund or stock.')
      need(cents(amount) >= 100, 'Enter how much to invest each month.')
      need(cents(limit) >= cents(amount), 'The limit must be at least the monthly amount.')
      await act(() => savePlan({ holdings, amount_cents: cents(amount), limit_cents: cents(limit), day: Number(day), on }, token))
      onSaved(true)
    } catch (e) {
      setProblem(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card data-testid="monthly-plan">
      <CardHeader>
        <CardTitle>Your plan</CardTitle>
        <CardDescription>The money goes to whatever is furthest below its share, so the mix is kept without selling. The app never sells by itself.</CardDescription>
      </CardHeader>
      <CardContent>
        <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); void save() }}>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <Field id="m-from" label="What to buy">
              <Select value={from} onValueChange={choose}>
                <SelectTrigger id="m-from" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="own">My own mix</SelectItem>
                  {v.mixes.map((m) => <SelectItem key={m.id} value={m.id}>{m.name}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field id="m-amount" label="Every month ($)"><Input id="m-amount" inputMode="decimal" autoComplete="off" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
            <Field id="m-limit" label="Total limit ($)" hint="For all months together."><Input id="m-limit" inputMode="decimal" autoComplete="off" value={limit} onChange={(e) => setLimit(e.target.value)} /></Field>
            <Field id="m-day" label="Day of the month" hint="Or the next trading day.">
              <Select value={day} onValueChange={setDay}>
                <SelectTrigger id="m-day" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>{Array.from({ length: 28 }, (_, i) => String(i + 1)).map((d) => <SelectItem key={d} value={d}>{d}</SelectItem>)}</SelectContent>
              </Select>
            </Field>
          </div>
          {mix && <p className="text-muted-foreground text-sm">{mix.description} An example, not advice.</p>}
          <MixRows rows={rows} onChange={(r) => { setRows(r); setFrom('own') }} max={10} rest="still to give out" />
          <label className="flex items-center gap-2 text-sm"><Switch checked={on} onCheckedChange={setOn} aria-label="Buy every month" /> Buy every month</label>
          {cents(amount) > 0 && cents(limit) >= cents(amount) && cents(limit) < 2 * cents(amount) && (
            <p className="text-warning text-sm">The total limit covers one month only. After that nothing more is bought until you raise it.</p>
          )}
          {raised && <p className="text-xs">A higher amount or limit disarms. You arm again with the new amounts.</p>}
          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" disabled={!token || busy}>{busy && <Loader2 className="animate-spin" />} Save plan</Button>
            {problem ? <p className="text-negative text-sm" role="alert">Not saved: {problem}</p>
              : unsaved && p ? <p className="text-warning text-sm" role="status">Not saved yet. The saved plan is still {planText(p)}.</p>
              : saved && p ? <p className="text-muted-foreground text-sm" role="status">Saved: {planText(p)}.</p> : null}
          </div>
        </form>
        {v.test && (
          <p className="text-muted-foreground mt-5 border-t pt-4 text-sm" data-testid="monthly-test">
            On past prices, {longDay(v.test.from)} to {longDay(v.test.to)}, the saved mix made {signedPct(v.test.per_year)} a year with a worst drop of {(v.test.worst_drop * 100).toFixed(0)}%.{' '}
            {v.benchmark} made {signedPct(v.test.benchmark_per_year)} with a worst drop of {(v.test.benchmark_worst_drop * 100).toFixed(0)}%. A drop like that can happen again at any time.
          </p>
        )}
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

function ArmDialog({ v, plan, token, act, onClose }: { v: MonthlyView; plan: MonthlyPlan; token: string; act: Act; onClose: () => void }) {
  const [typed, setTyped] = useState('')
  return (
    <FormDialog title="Buy with real money?" submit="Arm with real money" onClose={onClose}
      description={`The app will buy for ${planText(plan)} from your Alpaca account, up to ${usd(plan.limit_cents)} in total. It never sells by itself, also not when prices fall.`}
      onSubmit={async () => {
        need(typed.trim().split(/\s+/).join(' ') === v.phrase, 'Type the phrase exactly as shown.')
        await act(() => armMonthly(typed, plan, token))
      }}>
      <Field id="m-phrase" label={`Type: ${v.phrase ?? ''}`}><Input id="m-phrase" autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} /></Field>
    </FormDialog>
  )
}

function Results({ v, token, unsaved, onSell, onBuy }: { v: MonthlyView; token: string; unsaved: boolean; onSell: (symbol: string) => void; onBuy: () => void }) {
  const t = v.totals
  const series = useMemo<CompareSeries[]>(() => {
    const at = (d: string) => `${d}T21:00:00Z`
    return [
      { key: 'own', label: 'Your holdings', points: v.points.map((p) => ({ time: at(p.date), equity_cents: p.value_cents })) },
      { key: 'bench', label: `Same money in ${v.benchmark}`, points: v.points.map((p) => ({ time: at(p.date), equity_cents: p.benchmark_cents })), benchmark: true },
    ]
  }, [v.points, v.benchmark])
  const selling = (s: string) => v.orders.some((o) => o.open && o.side === 'sell' && o.symbol === s)
  return (
    <Card data-testid="monthly-results">
      <CardHeader>
        <CardTitle>Holdings</CardTitle>
        <CardDescription data-testid="monthly-next">
          {nextLine(v)}
          {v.plan && <span className="block">Saved plan: {planText(v.plan)}.</span>}
          {unsaved && <span className="text-warning block">The plan below has changes that are not saved. Save them before you buy.</span>}
        </CardDescription>
        <CardAction>
          <Button variant="outline" disabled={!token || !v.market_open || !!v.blocked || !v.connected || v.month_bought || unsaved} onClick={onBuy} title={!v.market_open ? 'Works while the market is open' : v.month_bought ? 'This month was already bought' : unsaved ? 'Save the plan first' : undefined}><Zap /> Buy now</Button>
        </CardAction>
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
            <TableHeader><TableRow><TableHead>Holding</TableHead><TableHead className="hidden text-right sm:table-cell">Shares</TableHead><TableHead className="text-right">Value</TableHead><TableHead className="text-right">Result</TableHead><TableHead /></TableRow></TableHeader>
            <TableBody>
              {v.holdings.map((h) => (
                <TableRow key={h.symbol}>
                  <TableCell className="font-mono font-semibold">{h.symbol}</TableCell>
                  <TableCell className="hidden text-right tabular-nums sm:table-cell">{shares(h.qty)}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(h.value_cents)}</TableCell>
                  <TableCell className={`text-right tabular-nums ${tone(h.value_cents - h.cost_cents)}`}>{h.cost_cents > 0 ? signedPct(h.value_cents / h.cost_cents - 1) : '—'}</TableCell>
                  <TableCell className="text-right">
                    <Button variant="ghost" size="sm" disabled={!token || !v.market_open || v.dry_run || selling(h.symbol)} onClick={() => onSell(h.symbol)}>{selling(h.symbol) ? 'Selling' : 'Sell'}</Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {v.purchases.length > 0 && (
          <Table data-testid="monthly-purchases">
            <TableHeader><TableRow><TableHead>Month</TableHead><TableHead>Bought</TableHead><TableHead className="text-right">Planned</TableHead><TableHead className="text-right">Paid</TableHead></TableRow></TableHeader>
            <TableBody>
              {v.purchases.map((p) => (
                <TableRow key={p.period}>
                  <TableCell>{month(p.period)}</TableCell>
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
            {v.dry_runs.slice(0, 10).map((o) => <p key={o.at + o.symbol} className="text-muted-foreground text-xs">{ago(o.at)}: {o.qty} {o.symbol} for at most {usd(o.limit_price_cents)} a share</p>)}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

/** Buying a fund or a mix every month in its own Alpaca account (D-077). */
export function MonthlyInvestingPage() {
  const [n, setN] = useState(0)
  const [saved, setSaved] = useState(false)
  const [unsaved, setUnsaved] = useState(false)
  const [token, setToken] = useApiToken()
  const [open, setOpen] = useState<{ kind: 'arm'; plan: MonthlyPlan } | { kind: 'buy'; plan: MonthlyPlan; parts: MonthlyPart[] } | { kind: 'accept' } | { kind: 'sell'; symbol: string } | null>(null)
  const load = useCallback((sig: AbortSignal) => getMonthly(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const poll = usePolling(load, 15_000, NO_EVENTS)
  const { data, error } = useKept(poll)
  const latest = useRef(poll)
  useEffect(() => { latest.current = poll }, [poll])
  // What a change returned counts until a refresh after it succeeds.
  const [changed, setChanged] = useState<{ view: MonthlyView; after: typeof poll } | null>(null)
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
  return (
    <div className="space-y-6">
      <Disclaimer title={v.mode === 'live' ? (v.lock.armed && !v.dry_run ? 'Real money: purchases are armed.' : 'Set up for real money, nothing is bought until you arm it.') : 'Virtual money until you switch to real money.'}>
        Buys a fund or a mix with the same amount every month and keeps it. No forecasts, no AI and no paid data feed. Funds can lose value for years. Dividends stay as cash and are left out of both results. Not financial advice.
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
      <Results v={v} token={t} unsaved={unsaved} onBuy={() => v.plan && setOpen({ kind: 'buy', plan: v.plan, parts: v.next_parts })} onSell={(symbol) => setOpen({ kind: 'sell', symbol })} />
      <PlanCard key={JSON.stringify(v.plan)} v={v} token={t} act={act} saved={saved} onSaved={setSaved} onUnsaved={setUnsaved} />
      <LockCard v={v} token={t} unsaved={unsaved} act={act} onArm={() => v.plan && setOpen({ kind: 'arm', plan: v.plan })} />
      {open?.kind === 'arm' && <ArmDialog v={v} plan={open.plan} token={t} act={act} onClose={close} />}
      {open?.kind === 'buy' && (
        <FormDialog title="Buy this month now?" submit={v.dry_run ? 'Log the orders' : 'Buy now'} onClose={close}
          description={v.dry_run ? 'Dry run: the orders are logged and not sent.' : `Buys for ${usd(open.plan.amount_cents)} with ${money(v)}. A month is bought once, so this replaces the scheduled purchase if it has not happened yet.`}
          onSubmit={() => act(() => buyMonth(open.plan, t))}>
          <ul className="divide-border divide-y rounded-md border text-sm" data-testid="monthly-buy-list">
            {open.parts.map((x) => (
              <li key={x.symbol} className="flex justify-between px-3 py-2"><span className="font-mono font-semibold">{x.symbol}</span><span className="tabular-nums">about {usd(x.amount_cents)}</span></li>
            ))}
          </ul>
        </FormDialog>
      )}
      {open?.kind === 'sell' && (
        <FormDialog title={`Sell all ${open.symbol}?`} submit={`Sell ${open.symbol}`} onClose={close}
          description={`Sells everything of ${open.symbol} at the market price, with ${money(v)}, and pauses the plan. This cannot be undone.${v.mode === 'live' ? ' A sale can mean tax.' : ''}`}
          onSubmit={() => act(() => sellHolding(open.symbol, t))} />
      )}
      {open?.kind === 'accept' && (
        <FormDialog title="Use the account as it is?" submit="Use it" onClose={close}
          description="The app takes over what the Alpaca account holds now and goes on from there. Purchases can continue after this."
          onSubmit={() => act(() => acceptAccount(t))} />
      )}
    </div>
  )
}
