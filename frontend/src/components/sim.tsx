import { TrendingDown, TrendingUp } from 'lucide-react'
import type { ComponentProps, ReactNode } from 'react'

import { StrategyBadge } from '@/components/StrategyBadge'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { navigate } from '@/hooks/useHashRoute'
import { ago, etShort, human, shares, tone, usd } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { Fill, Order, PositionView, RiskEvent, SimulationView, Trade } from '@/types/api'



/** Signed P&L: direction by icon, sign and colour. */
export function Pnl({ cents, className }: { cents: number; className?: string }) {
  const Icon = cents < 0 ? TrendingDown : TrendingUp
  return (
    <span className={cn('inline-flex items-center gap-1 tabular-nums', tone(cents), className)}>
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
    <div data-slot="kpi" className="min-w-0 space-y-1 px-4 py-3.5 shadow-[1px_0_0_0_var(--border),0_1px_0_0_var(--border)]">
      <div className="text-muted-foreground truncate text-xs font-medium">{label}</div>
      <div className="text-xl font-semibold tracking-tight tabular-nums">{value}</div>
      {sub && <div className="text-muted-foreground text-xs">{sub}</div>}
    </div>
  )
}

/** Headline numbers in one bordered strip, split by hairlines. Pass the column
 * counts as grid classes. */
export function KpiGroup({ className, children, ...props }: ComponentProps<'div'>) {
  return (
    <div data-slot="kpi-group" className={cn('bg-card grid grid-cols-2 overflow-hidden rounded-xl border shadow-sm', className)} {...props}>
      {children}
    </div>
  )
}

export function KpiStrip({ v }: { v: SimulationView }) {
  const s = v.session
  const start = s?.starting_capital_cents ?? 100000
  const equity = v.valuation?.equity_cents ?? v.account?.cash_cents ?? start
  // Stocks bought by hand are not in any of these amounts (D-072).
  const own = (v.valuation?.positions ?? []).filter((p) => !p.manual)
  const byHand = (v.valuation?.positions.length ?? 0) - own.length
  const pct = ((equity - start) / start) * 100
  return (
    <KpiGroup className="lg:grid-cols-5">
      <Kpi label="Equity" value={usd(equity)} sub={`Start ${usd(start)}${byHand ? ' · strategy only' : ''}`} />
      <Kpi label="Total P&L" value={<Pnl cents={equity - start} />} sub={`${pct >= 0 ? '+' : '−'}${Math.abs(pct).toFixed(2)}%`} />
      <Kpi label="Today" value={<Pnl cents={v.day_pnl_cents} />} sub={`Loss limit ${usd(v.limits.daily_loss_limit_cents)}`} />
      <Kpi
        label="Positions"
        value={`${own.length} / ${v.limits.max_open_positions}`}
        sub={`Exposure ${usd(v.valuation?.positions_value_cents ?? 0)} of ${usd(v.limits.max_exposure_cents)}${byHand ? ` · ${byHand} by hand` : ''}`}
      />
      <Kpi label="Entries today" value={`${v.trades_today} / ${v.limits.max_trades_per_day}`} sub={`Cash ${usd(v.valuation?.cash_cents ?? v.account?.cash_cents)}`} />
    </KpiGroup>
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

/** Where the price sits between the stop (left) and the target (right). */
function StopTarget({ p }: { p: PositionView }) {
  if (!p.stop_cents || !p.target_cents || p.target_cents <= p.stop_cents || p.mark_source === 'cost') return null
  const at = (cents: number) => Math.min(100, Math.max(0, ((cents - p.stop_cents!) / (p.target_cents! - p.stop_cents!)) * 100))
  const entry = at(p.cost_basis_cents / p.qty)
  const now = at(p.mark * 100)
  return (
    <div className="space-y-1" title={`Entry ${usd(Math.round(p.cost_basis_cents / p.qty))}, now ${p.mark.toFixed(2)}`}>
      <div className="bg-muted relative h-1.5 rounded-full">
        <span className={cn('absolute inset-y-0 rounded-full', now >= entry ? 'bg-positive' : 'bg-negative')}
          style={{ left: `${Math.min(entry, now)}%`, width: `${Math.abs(now - entry)}%` }} />
        <span className="bg-muted-foreground absolute -inset-y-0.5 w-0.5 -translate-x-1/2 rounded-full" style={{ left: `${entry}%` }} aria-hidden />
      </div>
      <div className="text-muted-foreground flex justify-between text-[11px] tabular-nums">
        <span>Stop {usd(p.stop_cents)}</span>
        <span>Target {usd(p.target_cents)}</span>
      </div>
    </div>
  )
}

/** Open positions as a short list; every column is on Positions & orders. */
export function PositionsList({ items }: { items: PositionView[] }) {
  if (items.length === 0) return <Empty>No open positions.</Empty>
  return (
    <ul className="divide-y">
      {items.map((p) => (
        <li key={p.symbol} className="space-y-2 py-3 first:pt-0 last:pb-0">
          <div className="flex items-baseline justify-between gap-3 text-sm">
            <span className="min-w-0 truncate">
              <span className="font-mono font-semibold">{p.symbol}</span>
              <span className="text-muted-foreground ml-2 text-xs tabular-nums">{shares(p.qty)} sh · {usd(p.market_value_cents)}</span>
            </span>
            <Pnl cents={p.unrealized_pnl_cents} className="font-medium" />
          </div>
          <StopTarget p={p} />
        </li>
      ))}
    </ul>
  )
}

/** journal: rows open the trade journal (off for backtest trades, which are not in it). */
export function TradesTable({ items, journal = true }: { items: Trade[]; journal?: boolean }) {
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
          <TableRow key={t.id} {...(journal && { className: 'cursor-pointer', onClick: () => navigate(`/journal?trade=${t.id}`), title: 'Open in the trade journal' })}>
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

const statusVariant: Record<Order['status'], 'success' | 'info' | 'danger' | 'outline'> = {
  filled: 'success', partially_filled: 'info', accepted: 'info', canceled: 'outline', rejected: 'danger',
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
              <Badge variant={e.blocking ? 'warning' : 'outline'}>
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
