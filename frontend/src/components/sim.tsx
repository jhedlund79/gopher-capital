import { TrendingDown, TrendingUp } from 'lucide-react'
import type { ReactNode } from 'react'

import { StrategyBadge } from '@/components/StrategyBadge'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ago, etShort, human, shares, usd } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { Fill, Order, PositionView, RiskEvent, SimulationView, Trade } from '@/types/api'



/** Signed P&L in monochrome: direction by icon and sign, losses in bold. */
export function Pnl({ cents, className }: { cents: number; className?: string }) {
  const Icon = cents < 0 ? TrendingDown : TrendingUp
  return (
    <span className={cn('inline-flex items-center gap-1 tabular-nums', cents < 0 && 'font-semibold', className)}>
      {cents !== 0 && <Icon className="size-3.5 shrink-0" aria-hidden />}
      {usd(cents, true)}
    </span>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="text-muted-foreground flex min-h-20 items-center justify-center text-sm">{children}</div>
}

export function Kpi({ label, value, sub }: { label: string; value: ReactNode; sub?: ReactNode }) {
  return (
    <Card className="gap-1 py-4">
      <CardContent className="space-y-1 px-4">
        <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{label}</div>
        <div className="text-2xl font-semibold tracking-tight tabular-nums">{value}</div>
        {sub && <div className="text-muted-foreground text-xs">{sub}</div>}
      </CardContent>
    </Card>
  )
}

export function KpiStrip({ v }: { v: SimulationView }) {
  const s = v.session
  const start = s?.starting_capital_cents ?? 100000
  const equity = v.valuation?.equity_cents ?? v.account?.cash_cents ?? start
  // Stocks bought by hand use none of the strategy's limits (D-072).
  const own = (v.valuation?.positions ?? []).filter((p) => !p.manual)
  const byHand = (v.valuation?.positions.length ?? 0) - own.length
  const pct = ((equity - start) / start) * 100
  return (
    <div className="grid grid-cols-2 gap-4 lg:grid-cols-5">
      <Kpi label="Equity" value={usd(equity)} sub={`Start ${usd(start)}`} />
      <Kpi label="Total P&L" value={<Pnl cents={equity - start} />} sub={`${pct >= 0 ? '+' : '−'}${Math.abs(pct).toFixed(2)}%`} />
      <Kpi label="Today" value={<Pnl cents={v.day_pnl_cents} />} sub={`${byHand ? 'Strategy only · loss' : 'Loss'} limit ${usd(v.limits.daily_loss_limit_cents)}`} />
      <Kpi
        label="Positions"
        value={`${own.length} / ${v.limits.max_open_positions}`}
        sub={`Exposure ${usd(own.reduce((sum, p) => sum + p.market_value_cents, 0))} of ${usd(v.limits.max_exposure_cents)}${byHand ? ` · ${byHand} by hand` : ''}`}
      />
      <Kpi label="Entries today" value={`${v.trades_today} / ${v.limits.max_trades_per_day}`} sub={`Cash ${usd(v.valuation?.cash_cents ?? v.account?.cash_cents)}`} />
    </div>
  )
}

export function PositionsTable({ items }: { items: PositionView[] }) {
  if (items.length === 0) return <Empty>No open positions.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Symbol</TableHead>
          <TableHead className="text-right">Qty</TableHead>
          <TableHead className="text-right">Avg cost</TableHead>
          <TableHead className="text-right">Mark</TableHead>
          <TableHead className="text-right">Stop</TableHead>
          <TableHead className="text-right">Target</TableHead>
          <TableHead className="text-right">Value</TableHead>
          <TableHead className="text-right">Unrealized</TableHead>
          <TableHead className="text-right">Opened</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((p) => (
          <TableRow key={p.symbol}>
            <TableCell className="font-mono font-medium">{p.symbol}</TableCell>
            <TableCell className="text-right tabular-nums">{shares(p.qty)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(Math.round(p.cost_basis_cents / p.qty))}</TableCell>
            <TableCell className="text-right tabular-nums">
              {p.mark_source === 'cost' ? '—' : p.mark.toFixed(2)}
              {p.mark_source === 'bar_fallback' && <span className="text-muted-foreground"> *</span>}
            </TableCell>
            <TableCell className="text-right tabular-nums">{usd(p.stop_cents)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(p.target_cents)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(p.market_value_cents)}</TableCell>
            <TableCell className="text-right">
              <Pnl cents={p.unrealized_pnl_cents} />
            </TableCell>
            <TableCell className="text-muted-foreground text-right text-xs">{etShort(p.opened_at)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

export function TradesTable({ items }: { items: Trade[] }) {
  if (items.length === 0) return <Empty>No closed trades yet.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Closed</TableHead>
          <TableHead>Symbol</TableHead>
          <TableHead>Strategy</TableHead>
          <TableHead className="text-right">Qty</TableHead>
          <TableHead className="text-right">Entry</TableHead>
          <TableHead className="text-right">Exit</TableHead>
          <TableHead>Exit reason</TableHead>
          <TableHead className="text-right">Fees</TableHead>
          <TableHead className="text-right">Net P&L</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((t) => (
          <TableRow key={t.id} className="cursor-pointer" onClick={() => (window.location.hash = `/journal?trade=${t.id}`)} title="Open in the trade journal">
            <TableCell className="text-muted-foreground text-xs">{etShort(t.closed_at)}</TableCell>
            <TableCell className="font-mono font-medium">{t.symbol}</TableCell>
            <TableCell>
              <StrategyBadge id={t.strategy} />
            </TableCell>
            <TableCell className="text-right tabular-nums">{shares(t.qty)}</TableCell>
            <TableCell className="text-right tabular-nums">{t.entry_price.toFixed(2)}</TableCell>
            <TableCell className="text-right tabular-nums">{t.exit_price.toFixed(2)}</TableCell>
            <TableCell>
              <Badge variant="outline">
                {human(t.exit_reason)}
              </Badge>
            </TableCell>
            <TableCell className="text-right tabular-nums">{usd(t.fees_cents)}</TableCell>
            <TableCell className="text-right">
              <Pnl cents={t.net_pnl_cents} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

const statusVariant: Record<Order['status'], 'default' | 'secondary' | 'outline'> = {
  filled: 'default', partially_filled: 'secondary', accepted: 'secondary', canceled: 'outline', rejected: 'outline',
}

export function OrdersTable({ items }: { items: Order[] }) {
  if (items.length === 0) return <Empty>No orders yet.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Created</TableHead>
          <TableHead>Symbol</TableHead>
          <TableHead>Side</TableHead>
          <TableHead className="text-right">Filled / qty</TableHead>
          <TableHead className="text-right">Avg price</TableHead>
          <TableHead>Status</TableHead>
          <TableHead>Reason</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((o) => (
          <TableRow key={o.id}>
            <TableCell className="text-muted-foreground text-xs">{etShort(o.created_at)}</TableCell>
            <TableCell className="font-mono font-medium">{o.symbol}</TableCell>
            <TableCell className={cn('uppercase', o.side === 'buy' ? 'font-semibold' : '')}>{o.side}</TableCell>
            <TableCell className="text-right tabular-nums">
              {shares(o.filled_qty)} / {shares(o.qty)}
            </TableCell>
            <TableCell className="text-right tabular-nums">{o.filled_qty > 0 ? usd(o.avg_fill_price_cents) : '—'}</TableCell>
            <TableCell>
              <Badge variant={statusVariant[o.status]}>
                {human(o.status)}
              </Badge>
            </TableCell>
            <TableCell className="text-muted-foreground max-w-[22rem] truncate text-xs" title={o.reject_reason || o.reason}>
              {o.reject_reason || human(o.reason)}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

export function FillsTable({ items }: { items: Fill[] }) {
  if (items.length === 0) return <Empty>No fills yet.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Time</TableHead>
          <TableHead>Symbol</TableHead>
          <TableHead>Side</TableHead>
          <TableHead className="text-right">Qty</TableHead>
          <TableHead className="text-right">Price</TableHead>
          <TableHead className="text-right">Slippage</TableHead>
          <TableHead className="text-right">Fee</TableHead>
          <TableHead>Price source</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((f) => (
          <TableRow key={f.id}>
            <TableCell className="text-muted-foreground text-xs">{etShort(f.filled_at)}</TableCell>
            <TableCell className="font-mono font-medium">{f.symbol}</TableCell>
            <TableCell className="uppercase">{f.side}</TableCell>
            <TableCell className="text-right tabular-nums">{shares(f.qty)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(f.price_cents)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(f.slippage_cents)}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(f.fee_cents)}</TableCell>
            <TableCell className="text-muted-foreground text-xs">{human(f.price_source)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

export function RiskEventsList({ items }: { items: RiskEvent[] }) {
  if (items.length === 0) return <Empty>No risk events.</Empty>
  return (
    <ul className="divide-y">
      {items.map((e) => (
        <li key={e.id} className="space-y-1 py-2.5 first:pt-0 last:pb-0">
          <div className="flex items-center justify-between gap-3">
            <span className="flex min-w-0 items-center gap-2">
              <Badge variant={e.blocking ? 'default' : 'outline'}>
                {human(e.kind)}
              </Badge>
              {e.symbol && <span className="font-mono text-xs font-medium">{e.symbol}</span>}
            </span>
            <span className="text-muted-foreground shrink-0 text-xs">{ago(e.occurred_at)}</span>
          </div>
          <p className="text-muted-foreground text-xs leading-relaxed">{e.message}</p>
        </li>
      ))}
    </ul>
  )
}
