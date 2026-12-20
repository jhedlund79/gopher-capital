import { OctagonPause, ShieldAlert, TrendingDown, TrendingUp } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { ago, exchangeTime, usd } from '@/lib/format'
import { getRiskEvents, getSimulation, getTrades } from '@/services/api'
import type { RiskEvent, SimulationView, Trade } from '@/types/api'

function Stat({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="space-y-1">
      <div className="text-muted-foreground text-xs">{label}</div>
      <div className="font-mono text-lg font-semibold tabular-nums">{value}</div>
      {hint && <div className="text-muted-foreground text-xs">{hint}</div>}
    </div>
  )
}

function Pnl({ cents }: { cents: number }) {
  const Icon = cents < 0 ? TrendingDown : TrendingUp
  return (
    <span className={`inline-flex items-center gap-1 font-mono tabular-nums ${cents < 0 ? 'font-semibold' : ''}`}>
      {cents !== 0 && <Icon className="size-3.5" />}
      {usd(cents, true)}
    </span>
  )
}

function Overview({ v }: { v: SimulationView }) {
  const s = v.session
  if (!s) {
    return (
      <p className="text-muted-foreground text-sm">
        No simulation yet. Start one with <code className="font-mono">make sim-start</code> while the server runs.
      </p>
    )
  }
  const equity = v.valuation?.equity_cents ?? v.account?.cash_cents ?? s.starting_capital_cents
  const total = equity - s.starting_capital_cents
  return (
    <div className="space-y-4">
      {v.day?.halted && (
        <Alert variant="destructive">
          <ShieldAlert />
          <AlertTitle>Trading halted for today</AlertTitle>
          <AlertDescription>{v.day.halt_reason}</AlertDescription>
        </Alert>
      )}
      {s.status === 'paused' && (
        <Alert>
          <OctagonPause />
          <AlertTitle>Paused: no new entries</AlertTitle>
          <AlertDescription>{s.notes || 'Open positions are still managed.'}</AlertDescription>
        </Alert>
      )}
      <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Equity" value={usd(equity)} hint={`started ${usd(s.starting_capital_cents)}`} />
        <Stat label="Total P&L" value={usd(total, true)} />
        <Stat label="Today" value={usd(v.day_pnl_cents, true)} hint={`loss limit ${usd(v.limits.daily_loss_limit_cents)}`} />
        <Stat label="Cash" value={usd(v.valuation?.cash_cents ?? v.account?.cash_cents)} />
      </div>
      <p className="text-muted-foreground text-xs">
        Entries today {v.trades_today}/{v.limits.max_trades_per_day} · open positions {v.valuation?.positions.length ?? 0}/
        {v.limits.max_open_positions} · ends {exchangeTime(s.ends_at)} · feed {v.feed.toUpperCase()} · slippage{' '}
        {v.execution.slippage_bps} bps
      </p>
      {v.valuation && v.valuation.positions.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Symbol</TableHead>
              <TableHead className="text-right">Qty</TableHead>
              <TableHead className="text-right">Mark</TableHead>
              <TableHead className="text-right">Stop / target</TableHead>
              <TableHead className="text-right">Unrealized</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {v.valuation.positions.map((p) => (
              <TableRow key={p.symbol}>
                <TableCell className="font-mono font-medium">{p.symbol}</TableCell>
                <TableCell className="text-right tabular-nums">{p.qty}</TableCell>
                <TableCell className="text-right tabular-nums">
                  {p.mark_source === 'cost' ? '—' : p.mark.toFixed(2)}
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  {usd(p.stop_cents)} / {usd(p.target_cents)}
                </TableCell>
                <TableCell className="text-right">
                  <Pnl cents={p.unrealized_pnl_cents} />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  )
}

function Trades({ items }: { items: Trade[] }) {
  if (items.length === 0) return <p className="text-muted-foreground text-sm">No closed trades yet.</p>
  return (
    <ul className="divide-y text-sm">
      {items.map((t) => (
        <li key={t.id} className="flex items-center justify-between gap-3 py-2">
          <span className="flex items-center gap-2">
            <span className="font-mono font-medium">{t.symbol}</span>
            <span className="text-muted-foreground text-xs tabular-nums">
              {t.qty} @ {t.entry_price.toFixed(2)} → {t.exit_price.toFixed(2)}
            </span>
            <Badge variant="outline">{t.exit_reason.replace(/_/g, ' ')}</Badge>
          </span>
          <Pnl cents={t.net_pnl_cents} />
        </li>
      ))}
    </ul>
  )
}

function Events({ items }: { items: RiskEvent[] }) {
  if (items.length === 0) return <p className="text-muted-foreground text-sm">No risk events.</p>
  return (
    <ul className="divide-y text-sm">
      {items.map((e) => (
        <li key={e.id} className="space-y-0.5 py-2">
          <div className="flex items-center justify-between gap-3">
            <span className="flex items-center gap-2">
              <Badge variant={e.blocking ? 'default' : 'outline'}>{e.kind.replace(/_/g, ' ')}</Badge>
              {e.symbol && <span className="font-mono text-xs">{e.symbol}</span>}
            </span>
            <span className="text-muted-foreground text-xs">{ago(e.occurred_at)}</span>
          </div>
          <p className="text-muted-foreground text-xs">{e.message}</p>
        </li>
      ))}
    </ul>
  )
}

export function SimulationPanel({ pollMs = 10_000 }: { pollMs?: number }) {
  const sim = usePolling(getSimulation, pollMs)
  const trades = usePolling(getTrades, pollMs)
  const events = usePolling(getRiskEvents, pollMs)
  const status = sim.kind === 'ready' ? sim.data.session?.status : undefined
  return (
    <Card className="md:col-span-2">
      <CardHeader>
        <CardTitle>Simulation</CardTitle>
        <CardDescription>Virtual $1,000 account. Simulated fills only, never real money.</CardDescription>
        {status && (
          <CardAction>
            <Badge variant={status === 'running' ? 'default' : 'outline'} className="capitalize">
              {status}
            </Badge>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="space-y-6">
        {sim.kind === 'loading' && <Skeleton className="h-24 w-full" />}
        {sim.kind === 'error' && (
          <Alert variant="destructive">
            <AlertTitle>Simulation unavailable</AlertTitle>
            <AlertDescription>{sim.message}</AlertDescription>
          </Alert>
        )}
        {sim.kind === 'ready' && <Overview v={sim.data} />}
        {sim.kind === 'ready' && sim.data.session && (
          <div className="grid gap-6 md:grid-cols-2">
            <section className="space-y-2">
              <h3 className="text-sm font-medium">Recent trades</h3>
              {trades.kind === 'ready' ? <Trades items={trades.data.trades} /> : <Skeleton className="h-16 w-full" />}
            </section>
            <section className="space-y-2">
              <h3 className="text-sm font-medium">Risk events</h3>
              {events.kind === 'ready' ? <Events items={events.data.events} /> : <Skeleton className="h-16 w-full" />}
            </section>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
