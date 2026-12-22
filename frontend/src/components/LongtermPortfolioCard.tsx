import { Wallet } from 'lucide-react'
import { useMemo, useState } from 'react'

import { CompareChart, type CompareSeries } from '@/components/CompareChart'
import { Empty, Kpi, KpiGroup } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { sessionDay, tone, usd } from '@/lib/format'
import type { LongtermPortfolio } from '@/types/longterm'

const pct = (x: number) => `${x > 0 ? '+' : x < 0 ? '−' : ''}${Math.abs(x * 100).toFixed(1)}%`
const list = (xs: string[]) => (xs.length ? xs.join(', ') : '—')

function StartForm({ replace, busy, onStart }: { replace: boolean; busy: boolean; onStart: (cents: number, replace: boolean) => void }) {
  const [capital, setCapital] = useState('1000')
  const cents = Math.round(Number(capital) * 100)
  const bad = !Number.isFinite(cents) || cents < 10_000 || cents > 100_000_000
  const button = (
    <Button disabled={busy || bad} onClick={replace ? undefined : () => onStart(cents, false)}>
      {replace ? 'Start a new one' : 'Start paper portfolio'}
    </Button>
  )
  return (
    <div className="flex flex-wrap items-end gap-3">
      <div className="space-y-1.5">
        <Label htmlFor="lt-capital">Virtual money ($)</Label>
        <Input id="lt-capital" className="w-32" inputMode="decimal" value={capital} onChange={(e) => setCapital(e.target.value)} />
      </div>
      {replace ? (
        <Dialog>
          <DialogTrigger asChild>{button}</DialogTrigger>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Replace the stopped portfolio?</DialogTitle>
              <DialogDescription>Its history is deleted and a new one starts from {usd(cents)}.</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
              <DialogClose asChild><Button onClick={() => onStart(cents, true)}>Replace it</Button></DialogClose>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : (
        button
      )}
    </div>
  )
}

/** The long-term picks followed forward with virtual money (D-062). */
export function LongtermPortfolioCard({ p, busy, onStart, onStop }: {
  p: LongtermPortfolio | null
  busy: boolean
  onStart: (cents: number, replace: boolean) => void
  onStop: () => void
}) {
  const series = useMemo<CompareSeries[]>(
    () =>
      p && p.points.length > 1
        ? [
            { key: 'p', label: 'Paper portfolio', points: p.points.map((x) => ({ time: `${x.date}T21:00:00Z`, equity_cents: x.value_cents })) },
            { key: 'b', label: `Hold ${p.benchmark}`, points: p.points.map((x) => ({ time: `${x.date}T21:00:00Z`, equity_cents: x.benchmark_cents })), benchmark: true },
          ]
        : [],
    [p],
  )
  const s = p?.stats
  return (
    <Card data-testid="longterm-portfolio">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Wallet className="size-4" aria-hidden /> Paper portfolio
        </CardTitle>
        <CardDescription>
          Buys the top list with virtual money, updates it once a month, and compares it with holding SPY. It keeps its own books, separate from the trading simulation, and places no orders. Give it at least a year before judging it.
        </CardDescription>
        {p && (
          <CardAction className="flex items-center gap-2">
            <Badge variant={p.active ? 'success' : 'outline'}>{p.active ? 'Running' : 'Stopped'}</Badge>
            {p.active && (
              <Dialog>
                <DialogTrigger asChild>
                  <Button variant="outline" size="sm" disabled={busy}>Stop</Button>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>Stop the paper portfolio?</DialogTitle>
                    <DialogDescription>Its history stays, but it cannot be resumed. You can start a new one.</DialogDescription>
                  </DialogHeader>
                  <DialogFooter>
                    <DialogClose asChild><Button variant="outline">Cancel</Button></DialogClose>
                    <DialogClose asChild><Button onClick={onStop}>Stop it</Button></DialogClose>
                  </DialogFooter>
                </DialogContent>
              </Dialog>
            )}
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-5">
        {p && s && (
          <>
            <KpiGroup className="lg:grid-cols-4">
              <Kpi label="Value" value={usd(s.value_cents)} sub={`started with ${usd(p.capital_cents)}`} />
              <Kpi label="Return" value={<span className={tone(s.return)}>{pct(s.return)}</span>} sub={`${p.benchmark} ${pct(s.benchmark_return)}`} />
              <Kpi label="Worst drop" value={pct(-s.max_drawdown)} sub={`${p.benchmark} ${pct(-s.benchmark_max_drawdown)}`} />
              <Kpi label="Trading costs" value={usd(s.costs_cents)} sub={`${s.trading_days} trading day${s.trading_days === 1 ? '' : 's'}`} />
            </KpiGroup>
            {p.active && p.trades.length === 0 && !p.pending && <Empty>The first ranking runs outside trading hours (before 8 AM or after 5 PM New York time).</Empty>}
            {p.pending && (
              <p className="text-sm" data-testid="lt-pending">
                Waiting for the next market close to buy: <span className="font-mono">{list(p.pending.picks)}</span>
              </p>
            )}
            {series.length > 0 && <CompareChart series={series} baselineCents={p.capital_cents} height={260} />}
            {p.positions.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Holding</TableHead>
                    <TableHead className="text-right">Value</TableHead>
                    <TableHead className="text-right">Since {p.basis_date ? sessionDay(p.basis_date) : 'last update'}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {p.positions.map((x) => (
                    <TableRow key={x.symbol}>
                      <TableCell className="font-mono font-semibold">
                        {x.symbol}
                        {x.stale && <Badge variant="outline" className="ml-2 font-sans" title="No current prices: renamed or delisted? It keeps its last value until the next monthly update sells it.">No price</Badge>}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{usd(x.value_cents)}</TableCell>
                      <TableCell className={`text-right tabular-nums ${tone(x.value_cents - x.cost_cents)}`}>{pct(x.cost_cents ? x.value_cents / x.cost_cents - 1 : 0)}</TableCell>
                    </TableRow>
                  ))}
                  <TableRow>
                    <TableCell className="text-muted-foreground">Cash</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(p.cash_cents)}</TableCell>
                    <TableCell />
                  </TableRow>
                </TableBody>
              </Table>
            )}
            {p.trades.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Monthly update</TableHead>
                    <TableHead>Bought</TableHead>
                    <TableHead>Sold</TableHead>
                    <TableHead className="text-right">Cost</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {[...p.trades].reverse().slice(0, 12).map((t) => (
                    <TableRow key={t.trade_date}>
                      <TableCell className="whitespace-nowrap">{sessionDay(t.trade_date)}</TableCell>
                      <TableCell className="font-mono text-xs whitespace-normal">{list(t.bought)}</TableCell>
                      <TableCell className="font-mono text-xs whitespace-normal">{list(t.sold)}</TableCell>
                      <TableCell className="text-right tabular-nums">{usd(t.cost_cents)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </>
        )}
        {(!p || !p.active) && <StartForm replace={p !== null} busy={busy} onStart={onStart} />}
      </CardContent>
    </Card>
  )
}
