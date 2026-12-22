import { CircleAlert, CircleX, FileUp, Loader2, LockKeyhole, Pencil, Plus, Trash2 } from 'lucide-react'
import { Fragment, useCallback, useRef, useState, type FormEvent, type ReactNode } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { friendlyError } from '@/components/LoadState'
import { Empty, Kpi, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useKept } from '@/hooks/useKept'
import { usePolling } from '@/hooks/usePolling'
import { longDay, shares, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { addSale, deleteSale, deleteVest, fileBase64, getRsu, importRsu, saveRsuSettings, saveVest } from '@/services/rsu'
import { authed, request } from '@/services/request'
import type { LiveEventType } from '@/types/api'
import type { RsuLot, RsuPlan, RsuView } from '@/types/rsu'

const NO_EVENTS: readonly LiveEventType[] = []
const priceFmt = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4 })
const pct = (x: number) => `${(x * 100).toFixed(1)}%`
/** A typed number ("1,234.5" or "$12") or NaN; empty is the fallback. "12,5" is refused, not read as 125. */
const num = (s: string, empty = NaN) => {
  const t = s.replace(/[$\s]/g, '')
  if (t.includes(',') && !/^-?\d{1,3}(,\d{3})+(\.\d*)?$/.test(t)) return NaN
  return t === '' ? empty : Number(t.replaceAll(',', ''))
}

function Field({ id, label, hint, children }: { id: string; label: string; hint?: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint && <p className="text-muted-foreground text-xs">{hint}</p>}
    </div>
  )
}

/** A form in a dialog: it stays open and shows the message when saving fails. */
function FormDialog({ title, description, submit, onSubmit, onClose, children }: {
  title: string
  description: string
  submit: string
  onSubmit: () => Promise<void>
  onClose: () => void
  children?: ReactNode
}) {
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const go = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setMsg('')
    try {
      await onSubmit()
      onClose()
    } catch (err) {
      setMsg(err instanceof Error ? err.message : String(err))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form onSubmit={(e) => void go(e)} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          {children}
          {msg && <p className="text-destructive text-sm" role="alert">{msg}</p>}
          <DialogFooter>
            <DialogClose asChild><Button type="button" variant="outline">Cancel</Button></DialogClose>
            <Button type="submit" disabled={busy}>{submit}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

const need = (ok: boolean, msg: string) => {
  if (!ok) throw new Error(msg)
}

function VestDialog({ lot, token, onDone, onClose }: { lot: RsuLot | null; token: string; onDone: () => void; onClose: () => void }) {
  const [date, setDate] = useState(lot?.date ?? '')
  const [grant, setGrant] = useState(lot?.grant ?? '')
  const [count, setCount] = useState(lot ? String(lot.shares) : '')
  const [withheld, setWithheld] = useState(lot?.withheld_known ? String(lot.withheld) : '')
  const [price, setPrice] = useState(lot?.price ? String(lot.price) : '')
  return (
    <FormDialog title={lot ? 'Edit vest' : 'Add a vest'} description="Copy these from your release confirmation. For a vest still to come, the date and the number of shares are enough."
      submit={lot ? 'Save' : 'Add vest'} onClose={onClose}
      onSubmit={async () => {
        const v = { date, grant, shares: num(count), withheld: withheld.trim() === '' ? null : num(withheld), price: num(price, 0) }
        need(date !== '', 'Enter the vest date.')
        need(v.shares > 0, 'Enter the number of shares.')
        need((v.withheld ?? 0) >= 0 && v.price >= 0, 'Shares withheld and price must be numbers.')
        await saveVest(lot?.id ?? null, v, token)
        onDone()
      }}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field id="v-date" label="Vest date"><Input id="v-date" type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field id="v-grant" label="Grant (optional)"><Input id="v-grant" value={grant} maxLength={80} onChange={(e) => setGrant(e.target.value)} /></Field>
        <Field id="v-shares" label="Shares vested" hint="Before taxes were taken out"><Input id="v-shares" inputMode="decimal" value={count} onChange={(e) => setCount(e.target.value)} /></Field>
        <Field id="v-withheld" label="Shares withheld for taxes" hint="Leave empty if not known yet"><Input id="v-withheld" inputMode="decimal" value={withheld} onChange={(e) => setWithheld(e.target.value)} /></Field>
        <Field id="v-price" label="Market price at vest ($)" hint="Your cost basis per share"><Input id="v-price" inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} /></Field>
      </div>
    </FormDialog>
  )
}

function SaleDialog({ lot, today, token, onDone, onClose }: { lot: RsuLot; today: string; token: string; onDone: () => void; onClose: () => void }) {
  const [date, setDate] = useState(today)
  const [count, setCount] = useState(String(lot.held))
  const [proceeds, setProceeds] = useState('')
  return (
    <FormDialog title="Record a sale" description={`From the ${longDay(lot.date)} vest: ${shares(lot.held)} shares left. This only records a sale you already made; it sells nothing.`}
      submit="Record sale" onClose={onClose}
      onSubmit={async () => {
        const n = num(count)
        const cents = Math.round(num(proceeds) * 100)
        need(date !== '', 'Enter the sale date.')
        need(n > 0, 'Enter the number of shares.')
        need(cents >= 0, 'Enter the proceeds.')
        await addSale({ vest_id: lot.id, date, shares: n, proceeds_cents: cents }, token)
        onDone()
      }}>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field id="s-date" label="Sale date"><Input id="s-date" type="date" min={lot.date} max={today} value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field id="s-shares" label="Shares sold"><Input id="s-shares" inputMode="decimal" value={count} onChange={(e) => setCount(e.target.value)} /></Field>
        <Field id="s-proceeds" label="Total proceeds ($)"><Input id="s-proceeds" inputMode="decimal" value={proceeds} onChange={(e) => setProceeds(e.target.value)} /></Field>
      </div>
    </FormDialog>
  )
}

const ACTIONS = { add: 'New', update: 'Update', same: 'Already here', skip: 'Skipped' } as const

function ImportCard({ symbol, version, token, onDone }: { symbol: string; version: string; token: string; onDone: () => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [file, setFile] = useState<{ name: string; content: string } | null>(null)
  const [plan, setPlan] = useState<RsuPlan | null>(null)
  const [planned, setPlanned] = useState('') // the version of the entries it was made for
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setMsg('')
    try {
      await fn()
    } catch (e) {
      setPlan(null)
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const choose = (f: File) =>
    run(async () => {
      need(f.size <= 5 << 20, 'The file is larger than 5 MB.')
      const content = await fileBase64(f)
      setFile({ name: f.name, content })
      setPlan(await importRsu(content, false, token))
      setPlanned(version)
    })
  const again = () =>
    run(async () => {
      setPlan(await importRsu(file!.content, false, token))
      setPlanned(version)
    })
  const apply = () =>
    run(async () => {
      const p = await importRsu(file!.content, true, token)
      setPlan(null)
      setFile(null)
      setMsg(`Imported: ${p.adds} new, ${p.updates} updated.`)
      onDone()
    })
  const changes = plan ? plan.adds + plan.updates : 0
  return (
    <Card data-testid="rsu-import">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><FileUp className="size-4" aria-hidden /> Import from Morgan Stanley at Work</CardTitle>
        <CardDescription>
          Download your vest or release history, or your gain/loss report, from their site as CSV or Excel and choose the file here. You see every line before anything is saved, and importing a newer file later adds no duplicates.
        </CardDescription>
        <CardAction>
          <input ref={input} type="file" accept=".csv,.xlsx,.txt" className="sr-only" aria-label="File to import" tabIndex={-1}
            onChange={(e) => {
              const f = e.target.files?.[0]
              e.target.value = ''
              if (f) void choose(f)
            }} />
          <Button variant="outline" disabled={busy || !token} onClick={() => input.current?.click()}>
            {busy ? <Loader2 className="animate-spin" /> : <FileUp />} Choose file
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        <p className="text-muted-foreground flex items-start gap-2 text-xs">
          <LockKeyhole className="mt-0.5 size-3.5 shrink-0" aria-hidden />
          The file is read on this computer and not kept. The app never asks for your Morgan Stanley login and does not connect to your account. Import vests first, then sales.
        </p>
        {msg && <p className="text-sm" role="status">{msg}</p>}
        {plan && file && (
          <div className="space-y-3">
            <p className="text-sm">
              <span className="font-medium">{file.name}</span>: {plan.kind === 'sales' ? 'sales' : 'vests'} of {symbol}. {plan.adds} new, {plan.updates} to update, {plan.same} already here, {plan.skips} skipped.
            </p>
            <div className="max-h-80 overflow-auto rounded-md border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Line</TableHead>
                    <TableHead>What happens</TableHead>
                    <TableHead>Date</TableHead>
                    <TableHead className="text-right">Shares</TableHead>
                    <TableHead className="text-right">{plan.kind === 'sales' ? 'Proceeds' : 'Withheld'}</TableHead>
                    <TableHead className="text-right">{plan.kind === 'sales' ? 'Vested' : 'Price'}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {plan.changes.map((c, i) => (
                    <TableRow key={i} className={c.action === 'skip' || c.action === 'same' ? 'text-muted-foreground' : ''}>
                      <TableCell className="whitespace-nowrap tabular-nums">{c.sheet ? `${c.sheet}, ` : ''}{c.line}</TableCell>
                      <TableCell className="whitespace-normal">{ACTIONS[c.action]}{c.reason ? `: ${c.reason}` : ''}</TableCell>
                      <TableCell className="whitespace-nowrap">{longDay(c.vest?.date ?? c.sale?.date ?? '')}</TableCell>
                      <TableCell className="text-right tabular-nums">{c.vest ? shares(c.vest.shares) : c.sale ? shares(c.sale.shares) : ''}</TableCell>
                      <TableCell className="text-right tabular-nums">{c.vest ? shares(c.vest.withheld) : c.sale ? usd(c.sale.proceeds_cents) : ''}</TableCell>
                      <TableCell className="text-right whitespace-nowrap tabular-nums">{c.vest ? (c.vest.price ? priceFmt.format(c.vest.price) : 'missing') : c.of ? longDay(c.of) : ''}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <div className="flex gap-2">
              {planned !== version ? (
                <Button disabled={busy} onClick={() => void again()}>Your entries changed: check the file again</Button>
              ) : (
              <Button disabled={busy || changes === 0} onClick={() => void apply()}>{changes === 0 ? 'Nothing new to import' : `Import ${changes} line${changes === 1 ? '' : 's'}`}</Button>
              )}
              <Button variant="outline" onClick={() => { setPlan(null); setFile(null) }}>Cancel</Button>
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function SavingsCard({ v, token, onDone }: { v: RsuView; token: string; onDone: () => void }) {
  const saved = v.settings.other_savings_cents
  const [other, setOther] = useState(saved === null ? '' : String(saved / 100))
  const [symbol, setSymbol] = useState(v.settings.symbol)
  const [msg, setMsg] = useState('')
  const share = v.totals.share_of_savings
  const save = async (e: FormEvent) => {
    e.preventDefault()
    setMsg('')
    const n = num(other, -1)
    if (Number.isNaN(n) || (other.trim() !== '' && n < 0)) return setMsg('Other savings must be a number.')
    try {
      await saveRsuSettings(symbol, other.trim() === '' ? null : Math.round(n * 100), token)
      setMsg('Saved.')
      onDone()
    } catch (err) {
      setMsg(err instanceof Error ? err.message : String(err))
    }
  }
  return (
    <Card data-testid="rsu-savings">
      <CardHeader>
        <CardTitle>{v.settings.symbol} as a share of your savings</CardTitle>
        <CardDescription>Your pay and these shares depend on the same company, which is why the share is worth watching.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        {share !== null ? (
          <div className="space-y-2">
            <div className="flex items-baseline justify-between gap-3">
              <span className="text-2xl font-semibold tabular-nums">{pct(share)}</span>
              <span className="text-muted-foreground text-sm">{usd(v.totals.value_cents)} of {usd(v.totals.value_cents + (saved ?? 0))}</span>
            </div>
            <div className="bg-muted h-2.5 overflow-hidden rounded-sm" role="img" aria-label={`${pct(share)} of savings`}>
              <div className="bg-foreground h-full" style={{ width: pct(share) }} />
            </div>
            <p className="text-sm">
              If {v.settings.symbol} fell 30%, your savings would fall {pct(share * 0.3)}, or {usd(Math.round(v.totals.value_cents * 0.3))}.
            </p>
          </div>
        ) : (
          <p className="text-muted-foreground text-sm">{saved === null ? 'Enter your other savings to see the share.' : 'The share appears once the latest price is in.'}</p>
        )}
        <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => void save(e)}>
          <Field id="r-other" label="Other savings and investments ($)"><Input id="r-other" inputMode="decimal" className="w-48" value={other} onChange={(e) => setOther(e.target.value)} placeholder="Everything except this stock" /></Field>
          <Field id="r-symbol" label="Stock"><Input id="r-symbol" className="w-24 font-mono" value={symbol} disabled={v.lots.length > 0} title={v.lots.length > 0 ? 'Fixed while there are vests' : undefined} onChange={(e) => setSymbol(e.target.value.toUpperCase())} /></Field>
          <Button type="submit" variant="outline" disabled={!token}>Save</Button>
          {msg && <span className="text-muted-foreground pb-2 text-sm" role="status">{msg}</span>}
        </form>
      </CardContent>
    </Card>
  )
}

type Open = { kind: 'vest'; lot: RsuLot | null } | { kind: 'sale'; lot: RsuLot } | { kind: 'delete-vest'; lot: RsuLot } | { kind: 'delete-sale'; id: number; label: string }

function Term({ l }: { l: RsuLot }) {
  if (l.held === 0) return <span className="text-muted-foreground">All sold or withheld</span>
  if (l.long_term) return <Badge variant="outline">Long-term</Badge>
  return <span>Long-term from {longDay(l.long_term_on)}<span className="text-muted-foreground block text-xs">{l.days_to_long_term} day{l.days_to_long_term === 1 ? '' : 's'} to go</span></span>
}

function LotsCard({ v, locked, open }: { v: RsuView; locked: boolean; open: (o: Open) => void }) {
  const past = v.lots.filter((l) => !l.upcoming)
  const next = v.lots.filter((l) => l.upcoming).reverse()
  const tools = (l: RsuLot) => (
    <div className="flex justify-end gap-1">
      {!l.upcoming && l.held > 0 && <Button variant="ghost" size="sm" disabled={locked} onClick={() => open({ kind: 'sale', lot: l })}>Record sale</Button>}
      <Button variant="ghost" size="icon" className="size-8" disabled={locked} aria-label={`Edit the ${longDay(l.date)} vest`} onClick={() => open({ kind: 'vest', lot: l })}><Pencil /></Button>
      <Button variant="ghost" size="icon" className="size-8" disabled={locked} aria-label={`Delete the ${longDay(l.date)} vest`} onClick={() => open({ kind: 'delete-vest', lot: l })}><Trash2 /></Button>
    </div>
  )
  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>Vested shares</CardTitle>
          <CardDescription>Cost basis is the market price on the vest date, which was already taxed as pay. Only the change since then is a gain or loss.</CardDescription>
          <CardAction><Button disabled={locked} onClick={() => open({ kind: 'vest', lot: null })}><Plus /> Add vest</Button></CardAction>
        </CardHeader>
        <CardContent>
          {past.length === 0 ? (
            <Empty>No vests yet. Import a file above, or add one by hand.</Empty>
          ) : (
            <Table data-testid="rsu-lots">
              <TableHeader>
                <TableRow>
                  <TableHead>Vested</TableHead>
                  <TableHead className="text-right">Held</TableHead>
                  <TableHead className="text-right">Price at vest</TableHead>
                  <TableHead className="text-right">Cost basis</TableHead>
                  <TableHead className="text-right">Value now</TableHead>
                  <TableHead className="text-right">Gain or loss</TableHead>
                  <TableHead>Holding period</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {past.map((l) => (
                  <Fragment key={l.id}>
                    <TableRow>
                      <TableCell>{longDay(l.date)}{l.grant && <span className="text-muted-foreground block max-w-40 truncate text-xs" title={l.grant}>{l.grant}</span>}</TableCell>
                      <TableCell className="text-right tabular-nums">{shares(l.held)}<span className="text-muted-foreground block text-xs">of {shares(l.shares)}{l.withheld > 0 ? `, ${shares(l.withheld)} for taxes` : ''}</span>{!l.withheld_known && <Badge variant="outline">Taxes not entered</Badge>}</TableCell>
                      <TableCell className="text-right tabular-nums">{l.needs_price ? <Badge variant="outline">Missing</Badge> : priceFmt.format(l.price)}</TableCell>
                      <TableCell className="text-right tabular-nums">{l.needs_price ? '—' : usd(l.basis_cents)}</TableCell>
                      <TableCell className="text-right tabular-nums">{v.quote.date ? usd(l.value_cents) : '—'}</TableCell>
                      <TableCell className="text-right">{l.gain_cents === null || l.held === 0 ? '—' : <Pnl cents={l.gain_cents} />}</TableCell>
                      <TableCell><Term l={l} /></TableCell>
                      <TableCell>{tools(l)}</TableCell>
                    </TableRow>
                    {l.sales.map((s) => (
                      <TableRow key={`s${s.id}`} className="text-muted-foreground text-xs">
                        <TableCell className="pl-6" colSpan={4}>Sold {shares(s.shares)} on {longDay(s.date)}</TableCell>
                        <TableCell className="text-right tabular-nums">{usd(s.proceeds_cents)}</TableCell>
                        <TableCell className="text-right">{s.gain_cents === null ? '—' : <Pnl cents={s.gain_cents} />}</TableCell>
                        <TableCell>{s.long_term ? 'Long-term' : 'Short-term'}</TableCell>
                        <TableCell className="text-right">
                          <Button variant="ghost" size="icon" className="size-7" disabled={locked} aria-label={`Delete the ${longDay(s.date)} sale`}
                            onClick={() => open({ kind: 'delete-sale', id: s.id, label: `${shares(s.shares)} shares on ${longDay(s.date)}` })}><Trash2 /></Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </Fragment>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      {next.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>Vests to come</CardTitle>
            <CardDescription>At today's price and before taxes. Not counted in your savings: they are not yours until they vest.</CardDescription>
          </CardHeader>
          <CardContent>
            <Table data-testid="rsu-upcoming">
              <TableHeader>
                <TableRow>
                  <TableHead>Vests on</TableHead>
                  <TableHead>Grant</TableHead>
                  <TableHead className="text-right">Shares</TableHead>
                  <TableHead className="text-right">Worth now</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {next.map((l) => (
                  <TableRow key={l.id}>
                    <TableCell>{longDay(l.date)}</TableCell>
                    <TableCell className="text-muted-foreground">{l.grant || '—'}</TableCell>
                    <TableCell className="text-right tabular-nums">{shares(l.shares)}</TableCell>
                    <TableCell className="text-right tabular-nums">{v.quote.date ? usd(Math.round(l.shares * v.quote.price * 100)) : '—'}</TableCell>
                    <TableCell>{tools(l)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </>
  )
}

function Body({ v, error, reload }: { v: RsuView; error: string; reload: () => void }) {
  const [state, setToken] = useApiToken()
  const [open, setOpen] = useState<Open | null>(null)
  const token = tokenOf(state)
  const done = () => {
    rememberManualToken(state)
    reload()
  }
  const close = () => setOpen(null)
  const t = v.totals
  const gain = t.long_term_gain_cents + t.short_term_gain_cents
  const priced = v.quote.date !== ''
  return (
    <div className="space-y-6">
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Kpi label={`${v.settings.symbol} held`} value={priced ? usd(t.value_cents) : `${shares(t.held)} sh`}
          sub={priced ? `${shares(t.held)} shares at ${priceFmt.format(v.quote.price)}, ${longDay(v.quote.date)} close` : 'Latest price not in yet'} />
        <Kpi label="Gain since vest" value={priced ? <Pnl cents={gain} /> : '—'} sub={t.missing_price ? `${t.missing_price} vest${t.missing_price === 1 ? '' : 's'} without a price left out` : `Cost basis ${usd(t.basis_cents)}`} />
        <Kpi label="Long-term shares" value={shares(t.long_term_held)} sub={`${shares(t.short_term_held)} still short-term`} />
        <Kpi label="Next vest" value={t.next_vest ? longDay(t.next_vest) : '—'} sub={t.upcoming_shares ? `${shares(t.upcoming_shares)} shares still to vest` : 'None entered'} />
      </div>
      {error && (
        <Alert>
          <CircleAlert />
          <AlertTitle>Not updated</AlertTitle>
          <AlertDescription>{friendlyError(error)}</AlertDescription>
        </Alert>
      )}
      {v.split_note && (
        <Alert variant="destructive">
          <CircleAlert />
          <AlertTitle>Stock split</AlertTitle>
          <AlertDescription>{v.split_note}</AlertDescription>
        </Alert>
      )}
      {t.missing_withheld > 0 && (
        <Alert>
          <CircleAlert />
          <AlertTitle>Shares held may be too high</AlertTitle>
          <AlertDescription>
            For {t.missing_withheld} vest{t.missing_withheld === 1 ? '' : 's'} the shares withheld for taxes are not entered, so all shares count as yours. Import a newer file or edit the vest; enter 0 if none were withheld.
          </AlertDescription>
        </Alert>
      )}
      {v.quote_error && (
        <Alert>
          <CircleAlert />
          <AlertTitle>Latest price not updated</AlertTitle>
          <AlertDescription>{friendlyError(v.quote_error)}</AlertDescription>
        </Alert>
      )}
      <ImportCard symbol={v.settings.symbol} version={JSON.stringify([v.settings.symbol, v.lots.map((l) => [l.id, l.date, l.shares, l.withheld, l.withheld_known, l.price, l.grant, l.sales])])} token={token} onDone={done} />
      <LotsCard v={v} locked={!token} open={setOpen} />
      <SavingsCard key={`${v.settings.symbol}-${v.settings.other_savings_cents}`} v={v} token={token} onDone={done} />
      <Alert>
        <CircleAlert />
        <AlertTitle>For orientation, not tax advice</AlertTitle>
        <AlertDescription>
          <ul className="list-disc space-y-1 pl-4">
            <li>A sale is long-term from the day after one full year. The app does not check wash sales: selling at a loss within 30 days of a vest can postpone that loss.</li>
            <li>Gain/loss reports often show a cost basis of zero for RSUs. Compare with the price at vest here before filing.</li>
            <li>What you enter stays in the app's database on this computer and in its backups. It is never sent to your phone or given to the AI.</li>
          </ul>
        </AlertDescription>
      </Alert>
      <ApiTokenField state={state} onChange={setToken} />
      {open?.kind === 'vest' && <VestDialog lot={open.lot} token={token} onDone={done} onClose={close} />}
      {open?.kind === 'sale' && <SaleDialog lot={open.lot} today={v.today} token={token} onDone={done} onClose={close} />}
      {open?.kind === 'delete-vest' && (
        <FormDialog title="Delete this vest?" submit="Delete" onClose={close}
          description={`${shares(open.lot.shares)} shares from ${longDay(open.lot.date)}${open.lot.sales.length ? ', and the sales recorded from it' : ''}.`}
          onSubmit={async () => { await deleteVest(open.lot.id, token); done() }} />
      )}
      {open?.kind === 'delete-sale' && (
        <FormDialog title="Delete this sale?" submit="Delete" description={open.label} onClose={close}
          onSubmit={async () => { await deleteSale(open.id, token); done() }} />
      )}
    </div>
  )
}

/** Asks for the token where this computer does not provide it (Docker, another
 * device): the server shows this page's data only after signing in. */
function SignIn({ onDone }: { onDone: () => void }) {
  const [state, setToken] = useApiToken()
  const [msg, setMsg] = useState('')
  if (state.kind !== 'manual') return null
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setMsg('')
    try {
      await request('/auth/session', authed('POST', state.token))
      rememberManualToken(state)
      onDone()
    } catch (err) {
      setMsg(friendlyError(err instanceof Error ? err.message : String(err)))
    }
  }
  return (
    <form className="space-y-3" onSubmit={(e) => void submit(e)}>
      <ApiTokenField state={state} onChange={setToken} />
      <Button type="submit" variant="outline" disabled={!state.token}>Sign in</Button>
      {msg && <p className="text-destructive text-sm" role="alert">{msg}</p>}
    </form>
  )
}

export function RsuPage() {
  const [n, setN] = useState(0)
  const load = useCallback((sig: AbortSignal) => getRsu(sig), [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const { data, error } = useKept(usePolling(load, 60_000, NO_EVENTS))
  if (!data && !error) return <Skeleton className="h-96 w-full" />
  if (!data)
    return (
      <div className="space-y-6">
        <Alert variant="destructive">
          <CircleX />
          <AlertTitle>Company stock unavailable</AlertTitle>
          <AlertDescription>{friendlyError(error)}</AlertDescription>
        </Alert>
        <SignIn onDone={() => setN((x) => x + 1)} />
      </div>
    )
  return <Body v={data} error={error} reload={() => setN((x) => x + 1)} />
}
