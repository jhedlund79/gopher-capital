import { Empty, Pnl } from '@/components/sim'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { strategyName, type StrategyRow } from '@/lib/strategies'


/**
 * Per-strategy results: trades, win rate and net P&L with a monochrome bar
 * showing each strategy's share of the absolute P&L.
 */
export function StrategyResultsTable({ rows, signals = false, empty = 'No closed trades yet.' }: { rows: StrategyRow[]; signals?: boolean; empty?: string }) {
  if (rows.length === 0) return <Empty>{empty}</Empty>
  const total = rows.reduce((s, r) => s + Math.abs(r.net_pnl_cents), 0)
  return (
    <Table aria-label="Results by strategy">
      <TableHeader>
        <TableRow>
          <TableHead>Strategy</TableHead>
          {signals && <TableHead className="text-right">Entry signals</TableHead>}
          {signals && <TableHead className="text-right">Executed</TableHead>}
          <TableHead className="text-right">Trades</TableHead>
          <TableHead className="text-right">Win rate</TableHead>
          <TableHead className="hidden w-[28%] md:table-cell">Share of P&amp;L</TableHead>
          <TableHead className="text-right">Net P&amp;L</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((r) => {
          const share = total > 0 ? Math.abs(r.net_pnl_cents) / total : 0
          return (
            <TableRow key={r.strategy}>
              <TableCell>
                <div className="font-medium">{strategyName(r.strategy)}</div>
                <div className="text-muted-foreground font-mono text-[11px]">{r.strategy}</div>
              </TableCell>
              {signals && <TableCell className="text-right tabular-nums">{r.entry_signals ?? 0}</TableCell>}
              {signals && <TableCell className="text-right tabular-nums">{r.executed ?? 0}</TableCell>}
              <TableCell className="text-right tabular-nums">
                {r.trades}
                {r.trades > 0 && <span className="text-muted-foreground"> ({r.wins}W)</span>}
              </TableCell>
              <TableCell className="text-right tabular-nums">{r.trades ? `${Math.round(r.win_rate * 100)}%` : '—'}</TableCell>
              <TableCell className="hidden md:table-cell">
                <div className="flex items-center gap-2">
                  <div className="bg-muted relative h-2 flex-1 overflow-hidden rounded-full">
                    <div
                      className={r.net_pnl_cents >= 0 ? 'bg-foreground h-full rounded-full' : 'bg-muted-foreground/60 h-full rounded-full'}
                      style={{ width: `${share * 100}%` }}
                    />
                  </div>
                  <span className="text-muted-foreground w-9 text-right text-xs tabular-nums">{Math.round(share * 100)}%</span>
                </div>
              </TableCell>
              <TableCell className="text-right">
                <Pnl cents={r.net_pnl_cents} />
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
