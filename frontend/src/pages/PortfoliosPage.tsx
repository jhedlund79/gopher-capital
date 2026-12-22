import { CircleAlert, CircleX, FlaskConical, Loader2, Plus, Trash2, X, Zap } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { CompareChart, type CompareSeries } from '@/components/CompareChart'
import { Field, FormDialog } from '@/components/FormDialog'
import { friendlyError } from '@/components/LoadState'
import { Empty, Kpi, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { navigate, useHashParams } from '@/hooks/useHashRoute'
import { useKept } from '@/hooks/useKept'
import { usePolling } from '@/hooks/usePolling'
import { longDay, num, sessionDay, signedPct, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { need } from '@/lib/utils'
import { buyWaitingNow, cancelOrder, createPortfolio, deletePortfolio, getPortfolios, placeOrder, simulateMix } from '@/services/invest'
import { once } from '@/services/request'
import type { LiveEventType } from '@/types/api'
import type { MixPart, MixSimulation, PaperPoint, PaperPortfolio, PortfoliosView, Rebalance } from '@/types/invest'

const NO_EVENTS: readonly LiveEventType[] = []
const REBALANCE: Record<Rebalance, string> = { none: 'Never', quarterly: 'Every quarter', yearly: 'Every year' }
const LENGTHS: [string, string][] = [['0', 'No end'], ['30', '30 days'], ['90', '90 days'], ['365', '1 year']]
const REASONS = { start: 'Starting mix', order: 'Your order', rebalance: 'Back to the mix', cancelled: 'Cancelled' } as const

const curves = (name: string, benchmark: string, points: PaperPoint[]): CompareSeries[] => {
  const at = (p: PaperPoint) => `${p.date}T21:00:00Z`
  return [
    { key: 'own', label: name, points: points.map((p) => ({ time: at(p), equity_cents: p.value_cents })) },
    { key: 'bench', label: `Hold ${benchmark}`, points: points.map((p) => ({ time: at(p), equity_cents: p.benchmark_cents })) },
  ]
}

interface Row {
  key: number
  symbol: string
  pct: string
}
let nextKey = 0
const row = (symbol = '', pct = ''): Row => ({ key: nextKey++, symbol, pct })

/** When a purchase is made: right away, or at the next closing price. */
function BuyWhen({ id, now, marketOpen, onChange }: { id: string; now: boolean; marketOpen: boolean; onChange: (now: boolean) => void }) {
  return (
    <Field id={id} label="Buy" hint={marketOpen ? undefined : 'Buying now works while the market is open.'}>
      <Select value={now ? 'now' : 'close'} onValueChange={(x) => onChange(x === 'now')}>
        <SelectTrigger id={id} className="w-full"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem value="now" disabled={!marketOpen}>Now, at the current price</SelectItem>
          <SelectItem value="close">At the next close</SelectItem>
        </SelectContent>
      </Select>
    </Field>
  )
}

/** The filled-in rows as a mix; throws a message for the form. */
function toMix(rows: Row[]): MixPart[] {
  const out = rows.filter((r) => r.symbol.trim() || r.pct.trim()).map((r) => {
    const symbol = r.symbol.trim().toUpperCase()
    const weight = Math.round(num(r.pct) * 100)
    need(symbol !== '', 'Enter a ticker on every line, or remove the line.')
    need(weight >= 1 && weight <= 10_000, `Enter a share of 0.01 to 100% for ${symbol}.`)
    return { symbol, weight_bps: weight }
  })
  need(out.reduce((s, x) => s + x.weight_bps, 0) <= 10_000, 'The shares add up to more than 100%.')
  return out
}

function SimulationResult({ s, benchmark }: { s: MixSimulation; benchmark: string }) {
  const series = useMemo(() => curves('This mix', benchmark, s.curve), [s, benchmark])
  const rows: [string, MixSimulation['stats'], number][] = [['This mix', s.stats, s.final_cents], [`Hold ${benchmark}`, s.benchmark_stats, s.benchmark_final_cents]]
  return (
    <section className="space-y-4 border-t pt-5" data-testid="mix-simulation" aria-label="Look back">
      <div>
        <h3 className="font-semibold">{usd(s.capital_cents)} from {longDay(s.from)} to {longDay(s.to)}</h3>
        {s.note && <p className="text-muted-foreground text-sm">{s.note}</p>}
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead />
            <TableHead className="text-right">Per year</TableHead>
            <TableHead className="text-right">Worst drop</TableHead>
            <TableHead className="text-right">End value</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map(([name, st, final]) => (
            <TableRow key={name}>
              <TableCell className="font-medium">{name}</TableCell>
              <TableCell className="text-right tabular-nums">{signedPct(st.cagr)}</TableCell>
              <TableCell className="text-right tabular-nums">{signedPct(-st.max_drawdown)}</TableCell>
              <TableCell className="text-right tabular-nums">{usd(final)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <CompareChart series={series} baselineCents={s.capital_cents} height={260} />
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Year</TableHead>
            <TableHead className="text-right">This mix</TableHead>
            <TableHead className="text-right">{benchmark}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {s.years.map((y) => (
            <TableRow key={y.label}>
              <TableCell>{y.label}</TableCell>
              <TableCell className={`text-right tabular-nums ${y.return > y.benchmark ? 'font-semibold' : ''}`}>{signedPct(y.return)}</TableCell>
              <TableCell className="text-right tabular-nums">{signedPct(y.benchmark)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <Alert>
        <CircleAlert />
        <AlertTitle>This look back flatters most mixes</AlertTitle>
        <AlertDescription>
          You pick these stocks today, knowing which companies did well. Nobody knew that at the start of the chart. Use it to see how rough the ride was, not to predict the return. Taxes are left out.
        </AlertDescription>
      </Alert>
    </section>
  )
}

/** Tickers in equal parts; whole hundredths of a percent, never above 100. */
const evenRows = (symbols: string[]) => symbols.map((s) => row(s, String(Math.floor(10_000 / symbols.length) / 100)))

function Builder({ v, picks, token, onCreated, onClose }: { v: PortfoliosView; picks: string[]; token: string; onCreated: (view: PortfoliosView) => void; onClose?: () => void }) {
  const [from, setFrom] = useState('own')
  const [name, setName] = useState(picks.length > 1 ? 'Recommended stocks' : picks.length ? `${picks[0]} recommendation` : '')
  const [capital, setCapital] = useState('10000')
  const [rows, setRows] = useState<Row[]>(() => (picks.length ? evenRows(picks) : [row(), row(), row()]))
  const [rebalance, setRebalance] = useState<Rebalance>('none')
  const [days, setDays] = useState('0')
  const [atClose, setAtClose] = useState(false)
  const [years, setYears] = useState('5')
  const [busy, setBusy] = useState<'' | 'create' | 'simulate'>('')
  const [msg, setMsg] = useState('')
  const [sim, setSim] = useState<{ s: MixSimulation; of: string } | null>(null)
  const now = v.market_open === true && !atClose
  const mix = v.mixes.find((m) => m.id === from)
  const total = rows.reduce((s, r) => s + (num(r.pct, 0) || 0), 0)
  // The result stays only while it belongs to what is filled in.
  const state = JSON.stringify([rows.map((r) => [r.symbol, r.pct]), rebalance, years])
  const choose = (id: string) => {
    const m = v.mixes.find((x) => x.id === id)
    setFrom(id)
    if (!name.trim() || name === mix?.name) setName(m?.name ?? '') // keep a typed name
    setRows(m ? m.holdings.map((h) => row(h.symbol, String(h.weight_bps / 100))) : [row(), row(), row()])
    setRebalance(m?.rebalance ?? 'none')
  }
  const edit = (key: number, change: Partial<Row>) => setRows(rows.map((r) => (r.key === key ? { ...r, ...change } : r)))
  const even = () => {
    const n = rows.filter((r) => r.symbol.trim()).length
    if (n) setRows(rows.map((r) => ({ ...r, pct: r.symbol.trim() ? String(Math.floor(10_000 / n) / 100) : '' })))
  }
  const run = async (kind: 'create' | 'simulate', fn: () => Promise<void>) => {
    setBusy(kind)
    setMsg('')
    try {
      await fn()
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy('')
    }
  }
  const create = () =>
    run('create', async () => {
      const cents = Math.round(num(capital) * 100)
      need(name.trim() !== '', 'Give the portfolio a name.')
      need(cents >= 10_000 && cents <= 1_000_000_000, 'The virtual money must be $100 to $10,000,000.')
      onCreated(await createPortfolio({ name: name.trim(), capital_cents: cents, holdings: toMix(rows), rebalance, days: Number(days), now: now || undefined }, token))
    })
  const simulate = () =>
    run('simulate', async () => {
      const holdings = toMix(rows)
      need(holdings.length > 0, 'Enter at least one stock.')
      setSim({ s: await simulateMix({ holdings, rebalance, years: Number(years) }, token), of: state })
    })
  return (
    <Card data-testid="portfolio-builder">
      <CardHeader>
        <CardTitle>New portfolio</CardTitle>
        <CardDescription>Pick your own stocks or funds, or start from a ready-made mix and change it. The mix is bought {now ? 'right away' : 'at the next market close'}.</CardDescription>
        {onClose && <CardAction><Button variant="ghost" size="icon" aria-label="Close" onClick={onClose}><X /></Button></CardAction>}
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          <Field id="p-from" label="Start from">
            <Select value={from} onValueChange={choose}>
              <SelectTrigger id="p-from" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="own">My own picks</SelectItem>
                {v.mixes.map((m) => <SelectItem key={m.id} value={m.id}>{m.name} ({m.horizon === 'long' ? 'long term' : 'medium term'})</SelectItem>)}
              </SelectContent>
            </Select>
          </Field>
          <Field id="p-name" label="Name"><Input id="p-name" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} /></Field>
          <Field id="p-capital" label="Virtual money ($)"><Input id="p-capital" inputMode="decimal" value={capital} onChange={(e) => setCapital(e.target.value)} /></Field>
          <Field id="p-days" label="Run for">
            <Select value={days} onValueChange={setDays}>
              <SelectTrigger id="p-days" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>{LENGTHS.map(([d, label]) => <SelectItem key={d} value={d}>{label}</SelectItem>)}</SelectContent>
            </Select>
          </Field>
          <BuyWhen id="p-when" now={now} marketOpen={v.market_open === true} onChange={(x) => setAtClose(!x)} />
          <Field id="p-rebalance" label="Return to this mix">
            <Select value={rebalance} onValueChange={(x) => setRebalance(x as Rebalance)}>
              <SelectTrigger id="p-rebalance" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>{(Object.keys(REBALANCE) as Rebalance[]).map((r) => <SelectItem key={r} value={r}>{REBALANCE[r]}</SelectItem>)}</SelectContent>
            </Select>
          </Field>
        </div>
        {mix && <p className="text-muted-foreground text-sm">{mix.description} An example to compare with, not advice.</p>}
        <div className="space-y-2">
          <div className="grid gap-x-6 gap-y-2 sm:grid-cols-2 xl:grid-cols-3">
            {rows.map((r, i) => (
              <div key={r.key} className="flex items-center gap-2">
                <Input aria-label={`Ticker ${i + 1}`} placeholder="Ticker" className="min-w-0 flex-1 font-mono uppercase" maxLength={10} value={r.symbol} onChange={(e) => edit(r.key, { symbol: e.target.value })} />
                <Input aria-label={`Share ${i + 1} in percent`} placeholder="0" inputMode="decimal" className="w-20 text-right tabular-nums" value={r.pct} onChange={(e) => edit(r.key, { pct: e.target.value })} />
                <span className="text-muted-foreground text-sm">%</span>
                <Button variant="ghost" size="icon" className="size-8" aria-label={`Remove line ${i + 1}`} disabled={rows.length === 1} onClick={() => setRows(rows.filter((x) => x.key !== r.key))}><X /></Button>
              </div>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" disabled={rows.length >= 30} onClick={() => setRows([...rows, row()])}><Plus /> Add stock</Button>
            <Button variant="outline" size="sm" onClick={even}>Split evenly</Button>
            <span className={`text-sm tabular-nums ${total > 100.001 ? 'text-destructive' : 'text-muted-foreground'}`} data-testid="mix-total">
              {total.toFixed(2).replace(/\.?0+$/, '')}% invested{total < 99.995 ? `, ${(100 - total).toFixed(2).replace(/\.?0+$/, '')}% stays in cash` : ''}
            </span>
          </div>
        </div>
        <div className="flex flex-wrap items-end gap-3">
          <Button disabled={busy !== '' || !token || !v.available} onClick={() => void create()}>
            {busy === 'create' && <Loader2 className="animate-spin" />} Start portfolio
          </Button>
          <div className="flex items-center gap-2">
            <Button variant="outline" disabled={busy !== '' || !token || !v.available} onClick={() => void simulate()}>
              {busy === 'simulate' ? <Loader2 className="animate-spin" /> : <FlaskConical />} Test on past prices
            </Button>
            <Select value={years} onValueChange={setYears}>
              <SelectTrigger aria-label="Years to look back" className="w-28"><SelectValue /></SelectTrigger>
              <SelectContent>{[1, 3, 5, 10].map((y) => <SelectItem key={y} value={String(y)}>{y} year{y === 1 ? '' : 's'}</SelectItem>)}</SelectContent>
            </Select>
          </div>
        </div>
        {msg && <p className="text-destructive text-sm" role="alert">{friendlyError(msg)}</p>}
        {sim && sim.of === state && <SimulationResult s={sim.s} benchmark={v.benchmark} />}
      </CardContent>
    </Card>
  )
}

type Open = { kind: 'buy'; symbol: string } | { kind: 'sell'; symbol: string } | { kind: 'delete' }

function OrderDialog({ p, side, symbol, benchmark, marketOpen, token, onDone, onClose }: {
  p: PaperPortfolio
  side: 'buy' | 'sell'
  symbol: string
  benchmark: string
  marketOpen: boolean
  token: string
  onDone: (v: PortfoliosView) => void
  onClose: () => void
}) {
  const [sym, setSym] = useState(symbol)
  const [amount, setAmount] = useState('')
  const [all, setAll] = useState(false)
  const [atClose, setAtClose] = useState(false)
  const now = side === 'buy' && marketOpen && !atClose
  const [run] = useState(once)
  const held = p.positions.find((x) => x.symbol === symbol)?.value_cents ?? 0
  return (
    <FormDialog title={side === 'buy' ? (symbol ? `Buy more ${symbol}` : 'Buy a stock') : `Sell ${symbol}`} submit={now ? 'Buy now' : side === 'buy' ? 'Place buy' : 'Place sell'} onClose={onClose}
      description={`${side === 'buy' ? `${usd(p.cash_cents)} in cash${p.orders.length ? ', less what waits below' : ''}.` : `Worth ${usd(held)} at the last close.`} Virtual money: it is carried out ${now ? 'right away at the current price' : 'at the next closing price'}.`}
      onSubmit={async () => {
        const cents = all ? 0 : Math.round(num(amount) * 100)
        need(sym.trim() !== '', 'Enter a ticker.')
        need(all || cents >= 100, 'Enter an amount of $1 or more.')
        onDone(await run((id) => placeOrder(p.id, { symbol: sym.trim().toUpperCase(), side, amount_cents: cents, all, ...(now && { now, request_id: id }) }, token)))
      }}>
      <div className="grid gap-4 sm:grid-cols-2">
        {side === 'buy' && <Field id="o-symbol" label="Ticker" hint={`Any US stock or fund, such as ${benchmark}`}><Input id="o-symbol" className="font-mono uppercase" maxLength={10} value={sym} disabled={symbol !== ''} onChange={(e) => setSym(e.target.value)} /></Field>}
        <Field id="o-amount" label="Amount ($)"><Input id="o-amount" inputMode="decimal" value={all ? '' : amount} placeholder={all ? 'Everything' : ''} disabled={all} onChange={(e) => setAmount(e.target.value)} /></Field>
        {side === 'buy' && <BuyWhen id="o-when" now={now} marketOpen={marketOpen} onChange={(x) => setAtClose(!x)} />}
        {side === 'sell' && (
          <div className="flex items-end"><Button type="button" variant={all ? 'default' : 'outline'} aria-pressed={all} onClick={() => setAll(!all)}>Sell all</Button></div>
        )}
      </div>
      {p.rebalance !== 'none' && (
        <p className="text-muted-foreground text-sm">This portfolio returns to its mix {REBALANCE[p.rebalance].toLowerCase()}. Trading by hand switches that off, so your order is not undone.</p>
      )}
    </FormDialog>
  )
}

function Detail({ p, v, token, onView }: { p: PaperPortfolio; v: PortfoliosView; token: string; onView: (view: PortfoliosView) => void }) {
  const [open, setOpen] = useState<Open | null>(null)
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const series = useMemo(() => curves(p.name, v.benchmark, p.points), [p, v.benchmark])
  const locked = !token
  const over = p.finished === true
  const close = () => setOpen(null)
  const act = async (fn: () => Promise<PortfoliosView>) => {
    setMsg('')
    setBusy(true)
    try {
      onView(await fn())
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const s = p.stats
  return (
    <Card data-testid="portfolio-detail">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">{p.name}{over && <Badge variant="outline">Finished</Badge>}</CardTitle>
        <CardDescription>
          Started {longDay(new Date(p.created_at).toLocaleDateString('en-CA', { timeZone: 'America/New_York' }))} with {usd(p.capital_cents)}{p.last_date ? ` · values from the ${sessionDay(p.last_date)} close` : ''}{p.ends ? ` · ${over ? 'ended' : 'ends'} ${longDay(p.ends)}` : ''}{p.rebalance !== 'none' ? ` · returns to its mix ${REBALANCE[p.rebalance].toLowerCase()}` : ''}
        </CardDescription>
        <CardAction className="flex gap-2">
          <Button disabled={locked || over || !v.available} onClick={() => setOpen({ kind: 'buy', symbol: '' })}><Plus /> Buy</Button>
          <Button variant="outline" size="icon" aria-label={`Delete ${p.name}`} disabled={locked} onClick={() => setOpen({ kind: 'delete' })}><Trash2 /></Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-6">
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          <Kpi label="Value" value={usd(s.value_cents)} sub={<Pnl cents={s.value_cents - p.capital_cents} />} />
          <Kpi label="Return" value={signedPct(s.return)} sub={`${v.benchmark} ${signedPct(s.benchmark_return)}`} />
          <Kpi label="Worst drop" value={signedPct(-s.max_drawdown)} sub={`${v.benchmark} ${signedPct(-s.benchmark_max_drawdown)}`} />
          <Kpi label="Cash" value={usd(p.cash_cents)} sub={`${usd(p.costs_cents)} trading costs`} />
        </div>
        {p.orders.length > 0 && (
          <section className="space-y-2" data-testid="waiting-orders">
            <div className="flex items-center justify-between gap-3">
              <h3 className="font-semibold">Waiting for the next close</h3>
              {v.market_open && !over && p.orders.some((o) => o.side === 'buy') && (
                <Button size="sm" disabled={locked || busy} onClick={() => void act(() => buyWaitingNow(p.id, token))}>
                  {busy ? <Loader2 className="animate-spin" /> : <Zap />} Buy now
                </Button>
              )}
            </div>
            <ul className="divide-y rounded-md border text-sm">
              {p.orders.map((o) => (
                <li key={o.id} className="flex items-center gap-3 px-3 py-1.5">
                  <span className="w-10">{o.side === 'buy' ? 'Buy' : 'Sell'}</span>
                  <span className="font-mono font-semibold">{o.symbol}</span>
                  <span className="ml-auto tabular-nums">{o.all ? 'everything' : usd(o.amount_cents)}</span>
                  <Button variant="ghost" size="icon" className="size-7" disabled={locked || busy} aria-label={`Cancel ${o.side} ${o.symbol}`} onClick={() => void act(() => cancelOrder(p.id, o.id, token))}><X /></Button>
                </li>
              ))}
            </ul>
          </section>
        )}
        {msg && <p className="text-destructive text-sm" role="alert">{friendlyError(msg)}</p>}
        {p.points.length > 1 && <CompareChart series={series} baselineCents={p.capital_cents} height={280} />}
        {p.positions.length === 0 ? (
          <Empty>{p.orders.length ? 'Your first purchases are made at the next close.' : 'Only cash so far. Use Buy to pick a stock.'}</Empty>
        ) : (
          <Table data-testid="holdings">
            <TableHeader>
              <TableRow>
                <TableHead>Holding</TableHead>
                <TableHead className="hidden sm:table-cell">Since</TableHead>
                <TableHead className="text-right">Value</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Part</TableHead>
                <TableHead className="text-right">Change</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {[...p.positions].sort((a, b) => b.value_cents - a.value_cents).map((x) => (
                <TableRow key={x.symbol}>
                  <TableCell><span className="font-mono font-semibold">{x.symbol}</span>{x.stale && <Badge variant="outline" className="ml-2">No price</Badge>}</TableCell>
                  <TableCell className="hidden sm:table-cell">{longDay(x.since)}</TableCell>
                  <TableCell className="text-right tabular-nums">{usd(x.value_cents)}</TableCell>
                  <TableCell className="hidden text-right tabular-nums sm:table-cell">{((x.value_cents / s.value_cents) * 100).toFixed(1)}%</TableCell>
                  <TableCell className="text-right tabular-nums">{signedPct(x.paid_cents ? x.value_cents / x.paid_cents - 1 : 0)}</TableCell>
                  <TableCell className="text-right whitespace-nowrap">
                    <Button variant="ghost" size="sm" disabled={locked || over || !v.available} aria-label={`Buy more ${x.symbol}`} onClick={() => setOpen({ kind: 'buy', symbol: x.symbol })}>Buy</Button>
                    <Button variant="ghost" size="sm" disabled={locked || over || !v.available} aria-label={`Sell ${x.symbol}`} onClick={() => setOpen({ kind: 'sell', symbol: x.symbol })}>Sell</Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {p.trades.length > 0 && (
          <Table data-testid="paper-trades">
            <TableHeader>
              <TableRow>
                <TableHead>Recent trades</TableHead>
                <TableHead>Stock</TableHead>
                <TableHead className="hidden sm:table-cell">Why</TableHead>
                <TableHead className="text-right">Amount</TableHead>
                <TableHead className="text-right">Result</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {p.trades.slice(-12).reverse().map((t, i) => (
                <TableRow key={`${t.date}-${t.symbol}-${t.side}-${i}`}>
                  <TableCell>{sessionDay(t.date)}</TableCell>
                  <TableCell>{t.side === 'buy' ? 'Buy' : 'Sell'} <span className="font-mono font-semibold">{t.symbol}</span></TableCell>
                  <TableCell className="text-muted-foreground hidden sm:table-cell">{REASONS[t.reason]}</TableCell>
                  <TableCell className="text-right tabular-nums">{t.reason === 'cancelled' ? 'Cancelled' : usd(t.amount_cents)}</TableCell>
                  <TableCell className="text-right">{t.side === 'sell' && t.reason !== 'cancelled' ? <Pnl cents={t.pnl_cents} /> : '—'}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
      {(open?.kind === 'buy' || open?.kind === 'sell') && (
        <OrderDialog p={p} side={open.kind} symbol={open.symbol} benchmark={v.benchmark} marketOpen={v.market_open === true} token={token} onDone={onView} onClose={close} />
      )}
      {open?.kind === 'delete' && (
        <FormDialog title={`Delete ${p.name}?`} description="Its holdings and history are removed for good. The other portfolios stay." submit="Delete" onClose={close}
          onSubmit={async () => onView(await deletePortfolio(p.id, token))} />
      )}
    </Card>
  )
}

function Overview({ v, selected, onSelect, onNew }: { v: PortfoliosView; selected: number; onSelect: (id: number) => void; onNew: () => void }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Your portfolios</CardTitle>
        <CardDescription>Each one is compared with putting the same money in {v.benchmark} on the day of its first purchase.</CardDescription>
        <CardAction><Button variant="outline" onClick={onNew}><Plus /> New portfolio</Button></CardAction>
      </CardHeader>
      <CardContent>
        <Table data-testid="portfolio-list">
          <TableHeader>
            <TableRow>
              <TableHead>Portfolio</TableHead>
              <TableHead className="text-right">Value</TableHead>
              <TableHead className="text-right">Return</TableHead>
              <TableHead className="text-right">{v.benchmark}</TableHead>
              <TableHead className="hidden text-right sm:table-cell">Worst drop</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {v.portfolios.map((p) => (
              <TableRow key={p.id} data-state={p.id === selected ? 'selected' : undefined}>
                <TableCell className="whitespace-normal">
                  <button type="button" className="text-left font-medium underline-offset-4 hover:underline" aria-pressed={p.id === selected} onClick={() => onSelect(p.id)}>{p.name}</button>
                </TableCell>
                <TableCell className="text-right tabular-nums">{usd(p.stats.value_cents)}</TableCell>
                <TableCell className={`text-right tabular-nums ${p.stats.return > p.stats.benchmark_return ? 'font-semibold' : ''}`}>{p.points.length ? signedPct(p.stats.return) : '—'}</TableCell>
                <TableCell className="text-right tabular-nums">{p.points.length ? signedPct(p.stats.benchmark_return) : '—'}</TableCell>
                <TableCell className="hidden text-right tabular-nums sm:table-cell">{p.points.length ? signedPct(-p.stats.max_drawdown) : '—'}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  )
}

export function PortfoliosPage() {
  const [n, setN] = useState(0)
  const [token, setToken] = useApiToken()
  const [picked, setPicked] = useState(0)
  const [building, setBuilding] = useState(false)
  // "#/portfolios?buy=NVDA,GE" opens the form with those stocks filled in.
  const buy = useHashParams().get('buy') ?? ''
  const picks = [...new Set(buy.toUpperCase().split(',').filter((s) => /^[A-Z][A-Z.]{0,9}$/.test(s)))].slice(0, 30)
  const closeBuilder = () => {
    setBuilding(false)
    if (buy) navigate('/portfolios')
  }
  const load = useCallback((sig: AbortSignal) => getPortfolios(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const { data: v, error } = useKept(usePolling(load, 30_000, NO_EVENTS))
  if (!v && !error) return <Skeleton className="h-96 w-full" />
  if (!v)
    return (
      <Alert variant="destructive">
        <CircleX />
        <AlertTitle>Paper portfolios unavailable</AlertTitle>
        <AlertDescription>{friendlyError(error)}</AlertDescription>
      </Alert>
    )
  const p = v.portfolios.find((x) => x.id === picked) ?? v.portfolios.at(0)
  const changed = () => {
    rememberManualToken(token)
    setN((x) => x + 1)
  }
  const failed = error || v.last_error
  return (
    <div className="space-y-6">
      <Alert>
        <CircleAlert />
        <AlertTitle>Virtual money only</AlertTitle>
        <AlertDescription>
          Buy at the current price while the market is open, or at the next closing price. Sales are made at the next close. Each has a {v.cost_bps / 100}% trading cost, and values are updated every evening. Dividends count as reinvested. Nothing here sends a real order or touches the 30-day run.
        </AlertDescription>
      </Alert>
      {!v.available && (
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>Alpaca keys needed</AlertTitle>
          <AlertDescription>Daily prices come from Alpaca. Add the keys to .env and restart.</AlertDescription>
        </Alert>
      )}
      {failed && (
        <Alert>
          <CircleAlert />
          <AlertTitle>Not updated</AlertTitle>
          <AlertDescription>{friendlyError(failed)}</AlertDescription>
        </Alert>
      )}
      {p && <Overview v={v} selected={p.id} onSelect={setPicked} onNew={() => setBuilding(true)} />}
      {(building || picks.length > 0 || !p) && (
        <Builder key={buy} v={v} picks={picks} token={tokenOf(token)} onClose={p ? closeBuilder : undefined}
          onCreated={(view) => {
            setPicked(view.portfolios.at(-1)?.id ?? 0)
            closeBuilder()
            changed()
          }} />
      )}
      {p && <Detail key={p.id} p={p} v={v} token={tokenOf(token)} onView={changed} />}
      <ApiTokenField state={token} onChange={setToken} />
    </div>
  )
}
