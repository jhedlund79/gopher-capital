import { ChevronDown, CircleAlert } from 'lucide-react'
import { useState } from 'react'

import { Field } from '@/components/FormDialog'
import { Empty, Kpi, KpiGroup, Pnl } from '@/components/sim'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { longDay, num, shares, usd } from '@/lib/format'
import { compare, limitsFor, plannable, planSale, saleTax, type TaxRates } from '@/lib/rsuPlan'
import type { RsuView } from '@/types/rsu'

/** The planner's inputs stay in this browser: tax details are not sent to the
 * server or kept in the database and its backups. */
export const RSU_PLAN_KEY = 'gopher-capital.rsuPlan'

const EMPTY = { long: '', short: '', niit: '', stateShort: '', stateLong: '', years: '10', stock: '7', fund: '7' }
type Inputs = typeof EMPTY

function savedInputs(): Inputs {
  try {
    const v = JSON.parse(localStorage.getItem(RSU_PLAN_KEY) ?? '{}') as Record<string, unknown>
    const out = { ...EMPTY }
    for (const k of Object.keys(EMPTY) as (keyof Inputs)[]) if (typeof v?.[k] === 'string') out[k] = v[k]
    return out
  } catch {
    return EMPTY
  }
}

const LONG = ['0', '15', '20']
const SHORT = ['10', '12', '22', '24', '32', '35', '37']
const pct = (x: number, digits = 1) => `${x < 0 ? '−' : ''}${Math.abs(x * 100).toFixed(digits)}%`
const dollars = (n: number) => n.toLocaleString('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 })
/** A typed percentage as a fraction, or NaN outside the range. */
const rate = (s: string, min: number, max: number, empty = NaN) => {
  const n = num(s.replace('%', ''), empty)
  return n >= min && n <= max ? n / 100 : NaN
}

function Choice({ id, label, hint, value, options, onChange }: { id: string; label: string; hint: string; value: string; options: [string, string][]; onChange: (v: string) => void }) {
  return (
    <Field id={id} label={label} hint={hint}>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger id={id} className="w-full"><SelectValue placeholder="Choose" /></SelectTrigger>
        <SelectContent>{options.map(([v, text]) => <SelectItem key={v} value={v}>{text}</SelectItem>)}</SelectContent>
      </Select>
    </Field>
  )
}

function Limits({ year, wanted }: { year: number; wanted: number }) {
  const { rows } = limitsFor(year)
  return (
    <Collapsible>
      <CollapsibleTrigger asChild><Button variant="ghost" size="sm" className="-ml-2"><ChevronDown /> Which rates are mine?</Button></CollapsibleTrigger>
      <CollapsibleContent className="space-y-3 pt-3">
        <Table data-testid="rsu-limits">
          <TableHeader>
            <TableRow>
              <TableHead>For sales in {year}</TableHead>
              <TableHead className="text-right">0% up to</TableHead>
              <TableHead className="text-right">15% up to</TableHead>
              <TableHead className="text-right">3.8% above</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((r) => (
              <TableRow key={r.status}>
                <TableCell className="whitespace-normal">{r.status}</TableCell>
                <TableCell className="text-right tabular-nums">{dollars(r.zero)}</TableCell>
                <TableCell className="text-right tabular-nums">{dollars(r.fifteen)}</TableCell>
                <TableCell className="text-right tabular-nums">{dollars(r.niit)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        <p className="text-muted-foreground text-xs">
          {year !== wanted && `The app has no ${wanted} limits yet, so these are for ${year}. `}
          The 0% and 15% limits are taxable income including the gain; above the 15% limit the rate is 20%. The 3.8% tax looks at modified adjusted gross income. From the{' '}
          <a className="underline underline-offset-2" href="https://www.irs.gov/taxtopics/tc409" target="_blank" rel="noreferrer">IRS</a>. Your state's tax office has the state rates.
        </p>
      </CollapsibleContent>
    </Collapsible>
  )
}

export function RsuPlanner({ v }: { v: RsuView }) {
  const [x, setX] = useState(savedInputs)
  const [typed, setTyped] = useState<Record<number, string>>({}) // shares per vest; missing = all of them
  const set = (k: keyof Inputs) => (value: string) => {
    const n = { ...x, [k]: value }
    setX(n)
    try {
      localStorage.setItem(RSU_PLAN_KEY, JSON.stringify(n))
    } catch {
      // Storage is off: the inputs last until the page is closed.
    }
  }
  const symbol = v.settings.symbol
  const lots = v.quote.date ? v.lots.filter(plannable) : []
  const unpriced = v.lots.filter((l) => !l.upcoming && l.held > 0 && l.needs_price).length
  if (lots.length === 0)
    return (
      <Card>
        <CardContent>
          <Empty>{!v.quote.date ? 'The planner needs the latest price, which is not in yet.' : unpriced ? 'Enter the price at vest under Shares to plan a sale.' : 'No vested shares to plan with yet. Add them under Shares.'}</Empty>
        </CardContent>
      </Card>
    )

  const text = (id: number, held: number) => typed[id] ?? String(held)
  const wrong = (id: number, held: number) => {
    const n = num(text(id, held), 0)
    return !(n >= 0 && n <= held)
  }
  const badShares = lots.some((l) => wrong(l.id, l.held))
  const sell = Object.fromEntries(lots.map((l) => [l.id, wrong(l.id, l.held) ? 0 : num(text(l.id, l.held), 0)]))
  const pick = (keep: (longTerm: boolean) => boolean) => setTyped(Object.fromEntries(lots.filter((l) => !keep(l.long_term)).map((l) => [l.id, '0'])))

  const stateShort = rate(x.stateShort, 0, 20, 0)
  const stateLong = rate(x.stateLong, 0, 20, 0)
  const badState = Number.isNaN(stateShort) || Number.isNaN(stateLong)
  const chosen = LONG.includes(x.long) && SHORT.includes(x.short) && ['yes', 'no'].includes(x.niit)
  const rates: TaxRates | null = chosen && !badState ? { long: Number(x.long) / 100, short: Number(x.short) / 100, niit: x.niit === 'yes', stateShort, stateLong } : null

  const plan = planSale(v, sell, rates)
  const tax = rates ? saleTax(plan, rates) : null
  const other = v.settings.other_savings_cents
  const all = other === null ? 0 : v.totals.value_cents + other - (tax ?? 0)

  const years = num(x.years)
  const stock = rate(x.stock, -50, 50)
  const fund = rate(x.fund, -50, 50)
  const growthOk = Number.isInteger(years) && years >= 1 && years <= 40 && !Number.isNaN(stock) && !Number.isNaN(fund)
  const c = rates && tax !== null && plan.value > 0 && growthOk ? compare(plan.value, plan.basis, tax, plan.unusedLoss + plan.postponedLoss, rates, years, stock, fund) : null
  const ahead = c ? c.move.net - c.keep.net : 0
  const year = limitsFor(Number(v.today.slice(0, 4)))

  return (
    <div className="space-y-6" data-testid="rsu-planner">
      <Card>
        <CardHeader>
          <CardTitle>Shares to sell</CardTitle>
          <CardDescription>What if you sold these today at {usd(Math.round(v.quote.price * 100))}, the {longDay(v.quote.date)} close? This is only a plan. The app can't sell them.</CardDescription>
          <CardAction className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => setTyped({})}>All</Button>
            <Button variant="outline" size="sm" onClick={() => pick((long) => long)}>Long-term only</Button>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-3">
          <Table data-testid="rsu-plan-lots">
            <TableHeader>
              <TableRow>
                <TableHead>Vested</TableHead>
                <TableHead>Sell</TableHead>
                <TableHead className="text-right">Value</TableHead>
                <TableHead className="text-right">Gain or loss</TableHead>
                <TableHead>Good to know</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {lots.map((l) => {
                const p = plan.lots.find((y) => y.id === l.id)
                return (
                  <TableRow key={l.id}>
                    <TableCell>{longDay(l.date)}<span className="text-muted-foreground block text-xs">{l.long_term ? 'Long-term' : 'Short-term'}</span></TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2">
                        <Input className="h-8 w-24" inputMode="decimal" aria-label={`Shares to sell from the ${longDay(l.date)} vest`} aria-invalid={wrong(l.id, l.held)}
                          value={text(l.id, l.held)} onChange={(e) => setTyped({ ...typed, [l.id]: e.target.value })} />
                        <span className="text-muted-foreground text-xs whitespace-nowrap">of {shares(l.held)}</span>
                      </div>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{p ? usd(p.value) : '—'}</TableCell>
                    <TableCell className="text-right">{p ? <Pnl cents={p.gain} /> : '—'}</TableCell>
                    <TableCell className="min-w-56 text-sm whitespace-normal">
                      {p?.wait && <>Waiting until {longDay(p.wait.until)} would save about {usd(p.wait.saves)} in tax. A price fall of {pct(p.wait.fall)} by then would cancel that.</>}
                      {p?.wash && <><Badge variant="outline">Wash sale</Badge> Another vest within 30 days can postpone this loss, so the estimate leaves it out.</>}
                      {p && !p.wait && !p.wash && <span className="text-muted-foreground">{p.gain < 0 ? 'The loss lowers the tax on other gains' : p.gain === 0 ? 'No gain to tax' : l.long_term ? 'Taxed at the long-term rate' : rates ? 'Waiting saves no tax at these rates' : 'Taxed as ordinary income'}</span>}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
          {badShares && <p className="text-negative text-sm" role="alert">Enter at most the shares you hold from each vest. A vest with a wrong number is left out.</p>}
          {unpriced > 0 && <p className="text-muted-foreground text-sm">{unpriced} vest{unpriced === 1 ? ' is' : 's are'} missing here because the price at vest is not entered.</p>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Your tax rates</CardTitle>
          <CardDescription>They depend on your income and state, so the app doesn't guess them. They stay in this browser and are not saved in the app's database.</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Choice id="t-long" label="Federal rate on long-term gains" hint="For shares held more than a year" value={x.long} options={LONG.map((r) => [r, `${r}%`])} onChange={set('long')} />
            <Choice id="t-short" label="Federal income tax bracket" hint="Used for shares held a year or less" value={x.short} options={SHORT.map((r) => [r, `${r}%`])} onChange={set('short')} />
            <Choice id="t-niit" label="3.8% net investment income tax" hint="Applies at higher incomes" value={x.niit} options={[['no', 'Does not apply'], ['yes', 'Applies']]} onChange={set('niit')} />
            <Field id="t-state-long" label="State rate on long-term gains (%)" hint="Some states tax these less. Empty means 0.">
              <Input id="t-state-long" inputMode="decimal" value={x.stateLong} onChange={(e) => set('stateLong')(e.target.value)} />
            </Field>
            <Field id="t-state-short" label="State rate on other income (%)" hint="Used for shares held a year or less. Empty means 0.">
              <Input id="t-state-short" inputMode="decimal" value={x.stateShort} onChange={(e) => set('stateShort')(e.target.value)} />
            </Field>
          </div>
          {badState && <p className="text-negative text-sm" role="alert">State rates must be between 0 and 20.</p>}
          <Limits year={year.year} wanted={Number(v.today.slice(0, 4))} />
        </CardContent>
      </Card>

      <KpiGroup className="lg:grid-cols-4" data-testid="rsu-plan-result">
        <Kpi label="Sale value" value={usd(plan.value)} sub={`${shares(plan.shares)} shares`} />
        <Kpi label="Estimated tax" value={tax === null ? '—' : usd(tax)} sub={tax === null ? 'Choose your tax rates' : plan.value > 0 ? `${pct(tax / plan.value)} of the sale` : 'Nothing to sell'} />
        <Kpi label="Left to invest" value={tax === null ? '—' : usd(plan.value - tax)} sub="After tax, before any fees" />
        <Kpi label={`${symbol} share of savings`} value={other === null || all <= 0 ? '—' : pct((v.totals.value_cents - plan.value) / all)}
          sub={other === null ? 'Enter your other savings under Shares' : `Now ${pct(v.totals.share_of_savings ?? 0)}`} />
      </KpiGroup>
      {(plan.unusedLoss > 0 || plan.postponedLoss > 0) && (
        <Alert>
          <CircleAlert />
          <AlertTitle>This sale has a loss</AlertTitle>
          <AlertDescription>
            <ul className="list-disc space-y-1 pl-4">
              {plan.unusedLoss > 0 && <li>{usd(plan.unusedLoss)} of losses are left after the gains here. They can lower tax on other gains this year, then up to $3,000 of other income ($1,500 if married filing separately). The rest carries over. The tax estimate does not count this; the comparison below sets it against the fund's gain at the end.</li>}
              {plan.postponedLoss > 0 && <li>{usd(plan.postponedLoss)} of losses may be postponed by a wash sale and are not in the tax estimate. A postponed loss is added to the cost basis of the newer shares.</li>}
            </ul>
          </AlertDescription>
        </Alert>
      )}

      <Card data-testid="rsu-compare">
        <CardHeader>
          <CardTitle>Keep the shares or move to an index fund</CardTitle>
          <CardDescription>The same shares both ways, sold at the end with tax paid. Nobody knows the growth rates, so try several.</CardDescription>
        </CardHeader>
        <CardContent className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-3">
            <Field id="g-years" label="Years"><Input id="g-years" inputMode="numeric" value={x.years} onChange={(e) => set('years')(e.target.value)} /></Field>
            <Field id="g-stock" label={`${symbol} growth a year (%)`}><Input id="g-stock" inputMode="decimal" value={x.stock} onChange={(e) => set('stock')(e.target.value)} /></Field>
            <Field id="g-fund" label="Fund growth a year (%)"><Input id="g-fund" inputMode="decimal" value={x.fund} onChange={(e) => set('fund')(e.target.value)} /></Field>
          </div>
          {!growthOk ? (
            <p className="text-negative text-sm" role="alert">Enter 1 to 40 whole years and growth between -50% and 50%.</p>
          ) : !c ? (
            <p className="text-muted-foreground text-sm">{rates ? 'Enter shares to sell above to compare.' : 'Choose your tax rates above to compare.'}</p>
          ) : (
            <>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead />
                    <TableHead className="text-right">Keep {symbol}</TableHead>
                    <TableHead className="text-right">Move to the fund</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody className="tabular-nums">
                  <TableRow><TableCell>Invested today</TableCell><TableCell className="text-right">{usd(c.keep.start)}</TableCell><TableCell className="text-right">{usd(c.move.start)}</TableCell></TableRow>
                  <TableRow><TableCell>Worth after {years} year{years === 1 ? '' : 's'}</TableCell><TableCell className="text-right">{usd(c.keep.end)}</TableCell><TableCell className="text-right">{usd(c.move.end)}</TableCell></TableRow>
                  <TableRow><TableCell>Tax when sold then</TableCell><TableCell className="text-right">{usd(c.keep.tax)}</TableCell><TableCell className="text-right">{usd(c.move.tax)}</TableCell></TableRow>
                  <TableRow className="font-medium"><TableCell>Left after tax</TableCell><TableCell className="text-right">{usd(c.keep.net)}</TableCell><TableCell className="text-right">{usd(c.move.net)}</TableCell></TableRow>
                  <TableRow><TableCell className="whitespace-normal">Lost if {symbol} falls 30% tomorrow</TableCell><TableCell className="text-right">{usd(Math.round(c.keep.start * 0.3))}</TableCell><TableCell className="text-right">{usd(0)}</TableCell></TableRow>
                </TableBody>
              </Table>
              <div className="space-y-1 text-sm">
                <p>
                  With these numbers, {Math.abs(ahead) < 100 ? 'both end about the same.' : <>{ahead > 0 ? 'moving' : 'keeping'} ends <span className="font-medium">{usd(Math.abs(ahead))}</span> ahead.</>}{' '}
                  Moving comes out ahead if {symbol} grows less than <span className="font-medium">{pct(c.breakEven)}</span> a year while the fund grows {pct(fund)}.
                </p>
                <p className="text-muted-foreground">An index fund falls with the market too, but it doesn't depend on one company, the one that also pays you.</p>
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <Alert>
        <CircleAlert />
        <AlertTitle>An estimate, not tax advice</AlertTitle>
        <AlertDescription>
          <ul className="list-disc space-y-1 pl-4">
            <li>One rate covers the whole sale. A large gain can push part of your income into a higher rate, and other gains or losses this year change the result.</li>
            <li>Wash sales are checked only against the vests entered here. Shares bought elsewhere, reinvested dividends and an IRA count too.</li>
            <li>The growth rates are before tax with dividends reinvested. Tax on dividends along the way is left out for both choices.</li>
            <li>The tax belongs to the year of the sale. Before selling, check your employer's trading windows and approval rules, and ask a tax adviser about large amounts.</li>
          </ul>
        </AlertDescription>
      </Alert>
    </div>
  )
}
