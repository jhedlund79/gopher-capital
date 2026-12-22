import { CircleHelp, Minus, ShieldOff, TrendingDown, TrendingUp } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { usePolling } from '@/hooks/usePolling'
import { exchangeTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { getMarketContext } from '@/services/marketContext'
import type { Regime, RegimeConfig, RegimeLevel } from '@/types/marketContext'

const labels: Record<RegimeLevel, string> = { risk_on: 'Risk-on', neutral: 'Neutral', risk_off: 'Risk-off', unknown: 'Unknown' }
const icons = { risk_on: TrendingUp, neutral: Minus, risk_off: TrendingDown, unknown: CircleHelp }

export function RegimeBadge({ level, className }: { level: RegimeLevel; className?: string }) {
  const Icon = icons[level]
  const variant = level === 'risk_on' ? 'success' : level === 'risk_off' ? 'danger' : level === 'neutral' ? 'secondary' : 'outline'
  return (
    <Badge variant={variant} className={className} data-testid="regime-badge">
      <Icon /> {labels[level]}
    </Badge>
  )
}

/** Compact header chip: the current regime, with its explanation on hover. */
export function RegimeChip({ always = false }: { always?: boolean }) {
  const mc = usePolling(getMarketContext, 60_000)
  if (mc.kind !== 'ready') return null
  const r = mc.data.regime
  return (
    <a href="#/scanner" className={always ? 'inline-flex' : 'hidden md:inline-flex'} title={`${r.summary}\n${r.enabled ? r.effect : 'Regime filter off'}`} aria-label={`Market regime ${labels[r.level]}`}>
      <RegimeBadge level={r.level} className={cn(!r.enabled && 'opacity-60')} />
    </a>
  )
}

const n2 = (v: number) => (v ? v.toFixed(2) : '—')

function Readings({ r, cfg }: { r: Regime; cfg: RegimeConfig }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Index</TableHead>
          <TableHead className="text-right">Price</TableHead>
          <TableHead className="text-right">{cfg.fast_ema}-day EMA</TableHead>
          <TableHead className="text-right">{cfg.slow_ema}-day EMA</TableHead>
          <TableHead className="text-right">Drawdown</TableHead>
          <TableHead className="text-right">Regime</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {r.readings.map((x) => (
          <TableRow key={x.symbol}>
            <TableCell className="font-mono font-medium">{x.symbol}</TableCell>
            <TableCell className="text-right tabular-nums" title={x.price_source === 'intraday' ? 'Last completed intraday bar' : 'Previous close'}>
              {n2(x.price)}
              {x.price_source === 'previous_close' && x.price > 0 && <span className="text-muted-foreground ml-1 text-[10px]">prev</span>}
            </TableCell>
            <TableCell className={cn('text-right tabular-nums', x.price && x.price < x.ema_fast && 'underline decoration-dotted underline-offset-4')}>{n2(x.ema_fast)}</TableCell>
            <TableCell className={cn('text-right tabular-nums', x.price && x.price < x.ema_slow && 'underline decoration-dotted underline-offset-4')}>{n2(x.ema_slow)}</TableCell>
            <TableCell className="text-right tabular-nums">{x.drawdown_pct < 0 ? `−${Math.abs(x.drawdown_pct).toFixed(2)}%` : '0.00%'}</TableCell>
            <TableCell className="text-right"><RegimeBadge level={x.level} /></TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** The deterministic market regime and what it does to entries. */
export function RegimeCard() {
  const mc = usePolling(getMarketContext, 30_000)
  if (mc.kind === 'loading') return <Skeleton className="h-48 w-full" />
  if (mc.kind === 'error')
    return (
      <Alert>
        <AlertTitle>Market regime unavailable</AlertTitle>
        <AlertDescription>{mc.message}</AlertDescription>
      </Alert>
    )
  const { regime: r, regime_config: cfg } = mc.data
  const Icon = icons[r.level]
  const reasons = r.readings.flatMap((x) => x.reasons.map((why) => ({ sym: x.symbol, why })))
  return (
    <Card data-testid="regime-card">
      <CardHeader>
        <CardTitle>Market regime</CardTitle>
        <CardDescription>
          {cfg.symbols.join(' + ')} vs its {cfg.fast_ema}/{cfg.slow_ema}-day EMAs and today's drawdown · as of {exchangeTime(r.as_of)}
        </CardDescription>
        <CardAction>
          {r.enabled ? <RegimeBadge level={r.level} /> : <Badge variant="outline"><ShieldOff /> Filter off</Badge>}
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-start gap-3">
          <div className={cn('flex size-10 shrink-0 items-center justify-center rounded-lg border',
            r.level === 'risk_on' && 'border-chart-up/40 bg-chart-up/15 text-chart-up',
            r.level === 'risk_off' && 'border-chart-down/40 bg-chart-down/15 text-chart-down')}>
            <Icon className="size-5" />
          </div>
          <div className="min-w-0 space-y-0.5">
            <p className="text-sm font-semibold">
              {labels[r.level]}
              <span className="text-muted-foreground font-normal"> · {r.enabled ? r.effect : 'shown for information; the filter is off in Risk & controls'}</span>
            </p>
            <p className="text-muted-foreground text-xs leading-relaxed">
              Risk-off when the index is below both EMAs or falls {cfg.risk_off_drawdown_pct}% from the higher of yesterday's close and today's high
              ({cfg.risk_off_action === 'block' ? 'new entries blocked' : `entries sized at ${cfg.risk_off_size_pct}%`}). Exits are never affected.
            </p>
          </div>
        </div>
        {r.readings.length > 0 && <Readings r={r} cfg={cfg} />}
        {reasons.length > 0 && (
          <details className="text-xs">
            <summary className="text-muted-foreground hover:text-foreground w-fit cursor-pointer">Why this reading</summary>
            <ul className="text-muted-foreground mt-2 space-y-1" aria-label="Regime explanation">
              {reasons.map((x, i) => (
                <li key={i} className="flex gap-2">
                  <span className="text-foreground w-9 shrink-0 font-mono">{x.sym}</span>
                  <span>{x.why}</span>
                </li>
              ))}
            </ul>
          </details>
        )}
      </CardContent>
    </Card>
  )
}
