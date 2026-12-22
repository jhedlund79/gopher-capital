import { ArrowRight, Download, GitCompareArrows, Loader2, Play, Square } from 'lucide-react'
import { useCallback, useState, type FormEvent } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { ComparisonDetail, ComparisonsTable } from '@/components/BacktestCompare'
import { EquityCurve } from '@/components/EquityCurve'
import { Empty, Kpi, KpiGroup, Pnl, TradesTable } from '@/components/sim'
import { StrategyPicker } from '@/components/StrategyPicker'
import { StrategyResultsTable } from '@/components/StrategyResults'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { usePolling } from '@/hooks/usePolling'
import { useStrategyChoice } from '@/hooks/useStrategyChoice'
import { etShort, human, usd } from '@/lib/format'
import { protectionVariants, variantLabel } from '@/lib/profiles'
import { rowsFromGroups, strategyLabel, strategyName } from '@/lib/strategies'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { cn } from '@/lib/utils'
import { cancelBacktest, getBacktest, getBacktests, startBacktest, startComparison } from '@/services/api'
import type { BacktestJob, BacktestList, BacktestMetrics, BacktestResult, BacktestSummary } from '@/types/api'

const isoDate = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`

function defaultRange(): [string, string] {
  const to = new Date()
  to.setDate(to.getDate() - 1)
  const from = new Date(to)
  from.setDate(from.getDate() - 30)
  return [isoDate(from), isoDate(to)]
}

const pct = (v: number, digits = 2) => `${v >= 0 ? '+' : '−'}${Math.abs(v).toFixed(digits)}%`

function NewRun({ list, onStarted }: { list: BacktestList; onStarted: (job: BacktestJob) => void }) {
  const [initFrom, initTo] = defaultRange()
  const [symbols, setSymbols] = useState(list.default_symbols.join(', '))
  const [from, setFrom] = useState(initFrom)
  const [to, setTo] = useState(initTo)
  const [name, setName] = useState('')
  const [fetchHistory, setFetchHistory] = useState(list.can_fetch)
  const [capital, setCapital] = useState(String((list.default_capital_cents || 100000) / 100))
  const [scale, setScale] = useState(true)
  const strategies = useStrategyChoice()
  const capitalCents = Math.round(Number(capital.replace(/[$,\s]/g, '')) * 100)
  const capitalOK = Number.isFinite(capitalCents) && capitalCents >= 10_000 && capitalCents <= 1_000_000_000
  const custom = capitalOK && capitalCents !== list.default_capital_cents
  const [tokenState, setToken] = useApiToken()
  const token = tokenOf(tokenState)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const running = list.current?.status === 'running' || list.current?.status === 'preparing'
  const [mode, setMode] = useState<'single' | 'compare'>('single')
  const [profile, setProfile] = useState('current')
  const profiles = list.profiles ?? []
  const [variants, setVariants] = useState<string[]>(() => profiles.map((p) => p.id))
  const [oos, setOos] = useState('30')
  const [folds, setFolds] = useState('3')
  const [aiCompare, setAICompare] = useState(true)
  const variantOptions = [{ id: 'current', name: 'Current settings', summary: 'Your saved risk limits and strategy parameters' }, ...profiles, ...protectionVariants]
  const replays = variants.length * (oos === '0' ? 1 : 2 * Number(folds)) + (aiCompare ? 2 : 0)
  const compareOK = mode === 'single' || variants.length > 0 || aiCompare

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const syms = symbols.split(/[\s,]+/).map((s) => s.trim().toUpperCase()).filter(Boolean)
      const base = { name: name.trim(), symbols: syms, from, to, fetch: fetchHistory, starting_capital_cents: capitalCents, scale_limits: custom && scale,
        ...(strategies.selected.length ? { strategies: strategies.selected } : {}) }
      const job = mode === 'compare'
        ? await startComparison({ ...base, variants: variantOptions.map((v) => v.id).filter((v) => variants.includes(v)),
          oos_pct: Number(oos), folds: oos === '0' ? undefined : Number(folds), ai_compare: aiCompare }, token)
        : await startBacktest({ ...base, profile: profile === 'current' ? undefined : profile }, token)
      rememberManualToken(tokenState)
      onStarted(job)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>New backtest</CardTitle>
        <CardDescription>
          {mode === 'single'
            ? 'Replays historical 5-minute bars through the selected strategies, risk limits and simulated broker. The local AI is not replayed.'
            : 'Replays the same data once per variant and shows the results side by side, optionally with a walk-forward split and an AI-gate check.'}
        </CardDescription>
        <CardAction>
          <ToggleGroup type="single" variant="outline" size="sm" value={mode} onValueChange={(v) => v && setMode(v as typeof mode)} aria-label="Backtest mode">
            <ToggleGroupItem value="single" className="px-3"><Play /> Single run</ToggleGroupItem>
            <ToggleGroupItem value="compare" className="px-3"><GitCompareArrows /> Compare</ToggleGroupItem>
          </ToggleGroup>
        </CardAction>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="grid gap-4 md:grid-cols-2 xl:grid-cols-[2fr_1fr_1fr]">
          <div className="space-y-2 md:col-span-2 xl:col-span-1">
            <Label htmlFor="bt-symbols">Symbols</Label>
            <Input id="bt-symbols" value={symbols} onChange={(e) => setSymbols(e.target.value)} className="font-mono" placeholder="SPY, AAPL" />
          </div>
          <div className="space-y-2">
            <Label htmlFor="bt-from">From</Label>
            <Input id="bt-from" type="date" value={from} onChange={(e) => setFrom(e.target.value)} className="tabular-nums" />
          </div>
          <div className="space-y-2">
            <Label htmlFor="bt-to">To</Label>
            <Input id="bt-to" type="date" value={to} onChange={(e) => setTo(e.target.value)} className="tabular-nums" />
          </div>
          <div className="space-y-2 md:col-span-2 xl:col-span-1">
            <Label htmlFor="bt-name">Name (optional)</Label>
            <Input id="bt-name" value={name} maxLength={100} onChange={(e) => setName(e.target.value)} placeholder="e.g. November, default params" />
          </div>
          <div className="space-y-2">
            <Label htmlFor="bt-capital">Starting capital ($)</Label>
            <Input id="bt-capital" inputMode="decimal" value={capital} onChange={(e) => setCapital(e.target.value)}
              aria-invalid={!capitalOK} className="tabular-nums" />
            {!capitalOK && <p className="text-xs font-medium">Enter between $100 and $10,000,000.</p>}
          </div>
          <div className="flex items-end pb-2">
            <label className={cn('flex items-start gap-2 text-sm', !custom && 'text-muted-foreground')}>
              <input type="checkbox" className="accent-foreground mt-0.5 size-4" checked={scale} disabled={!custom}
                onChange={(e) => setScale(e.target.checked)} />
              <span>
                Scale risk limits with capital
                <span className="text-muted-foreground block text-xs">
                  {custom
                    ? `Position size, exposure and loss limits × ${(capitalCents / list.default_capital_cents).toFixed(2)}`
                    : `Limits are set for ${usd(list.default_capital_cents)}`}
                </span>
              </span>
            </label>
          </div>
          <div className="space-y-2 md:col-span-2 xl:col-span-3">
            <Label id="bt-strategies-label">Strategies</Label>
            <StrategyPicker id="bt-strategies" all={strategies.all} selected={strategies.selected} onChange={strategies.setSelected} />
            <p className="text-muted-foreground text-xs">
              {strategies.selected.length > 1
                ? 'Selected strategies trade one shared account; every entry passes the same risk rules, and results are split by strategy.'
                : 'Pick one strategy to test it alone, or several to see how they combine. "Live" marks the strategies enabled in Settings.'}
            </p>
          </div>
          {mode === 'single' ? (
            <div className="space-y-2 md:col-span-2 xl:col-span-3">
              <Label htmlFor="bt-profile">Risk profile</Label>
              <Select value={profile} onValueChange={setProfile}>
                <SelectTrigger id="bt-profile" className="w-full sm:w-80"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {variantOptions.map((v) => <SelectItem key={v.id} value={v.id}>{v.name}</SelectItem>)}
                </SelectContent>
              </Select>
              <p className="text-muted-foreground text-xs">{variantOptions.find((v) => v.id === profile)?.summary}</p>
            </div>
          ) : (
            <div className="grid gap-4 rounded-lg border p-4 md:col-span-2 xl:col-span-3 xl:grid-cols-[2fr_1fr_1fr]" data-testid="compare-options">
              <fieldset className="space-y-2">
                <legend className="mb-2 text-sm font-medium">Variants (side by side)</legend>
                <div className="grid gap-2 sm:grid-cols-2">
                  {variantOptions.map((v) => (
                    <label key={v.id} className="hover:bg-muted/30 flex items-start gap-2 rounded-md border p-2.5 text-sm">
                      <input type="checkbox" className="accent-foreground mt-0.5 size-4" checked={variants.includes(v.id)}
                        disabled={!variants.includes(v.id) && variants.length >= 4}
                        onChange={(e) => setVariants(e.target.checked ? [...variants, v.id] : variants.filter((x) => x !== v.id))} />
                      <span>
                        <span className="font-medium">{v.name}</span>
                        <span className="text-muted-foreground block text-xs leading-snug">{v.summary}</span>
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>
              <div className="space-y-2">
                <Label htmlFor="bt-oos">Walk-forward split</Label>
                <Select value={oos} onValueChange={setOos}>
                  <SelectTrigger id="bt-oos" className="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="0">Off: whole period</SelectItem>
                    {['20', '30', '40', '50'].map((v) => <SelectItem key={v} value={v}>Hold out the last {v}%</SelectItem>)}
                  </SelectContent>
                </Select>
                {oos !== '0' && (
                  <Select value={folds} onValueChange={setFolds}>
                    <SelectTrigger className="w-full" aria-label="Held-out periods"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="1">Once, at the end</SelectItem>
                      {['2', '3', '4'].map((v) => <SelectItem key={v} value={v}>{v} periods, one after another</SelectItem>)}
                    </SelectContent>
                  </Select>
                )}
                <p className="text-muted-foreground text-xs">
                  Variants are compared on the earlier part, then checked on held-out sessions they never saw. Several periods show if a result repeats or was one lucky stretch.
                </p>
              </div>
              <div className="space-y-2">
                <span className="text-sm font-medium">AI check</span>
                <label className="flex items-start gap-2 text-sm">
                  <input type="checkbox" className="accent-foreground mt-0.5 size-4" checked={aiCompare} onChange={(e) => setAICompare(e.target.checked)} />
                  <span>
                    AI gate vs strategy only
                    <span className="text-muted-foreground block text-xs">Uses stored local-AI reviews only; never calls a model. Marked unavailable if none exist.</span>
                  </span>
                </label>
                <p className="text-muted-foreground text-xs tabular-nums">Up to {replays} replays · runs one at a time, cancellable</p>
              </div>
            </div>
          )}
          <div className="flex items-end md:col-span-2 xl:col-span-3">
            <ApiTokenField state={tokenState} onChange={setToken} />
          </div>
          <div className="flex flex-wrap items-center justify-between gap-4 md:col-span-2 xl:col-span-3">
            <label className={cn('flex items-center gap-2 text-sm', !list.can_fetch && 'text-muted-foreground')}>
              <input type="checkbox" className="accent-foreground size-4" checked={fetchHistory} disabled={!list.can_fetch}
                onChange={(e) => setFetchHistory(e.target.checked)} />
              <Download className="size-4" aria-hidden />
              Download missing history from Alpaca first
              {!list.can_fetch && <span className="text-xs">(needs Alpaca keys in .env)</span>}
            </label>
            <Button type="submit" disabled={busy || running || !token || !capitalOK || !compareOK}>
              {mode === 'compare' ? <GitCompareArrows /> : <Play />}{' '}
              {running ? 'A backtest is running' : busy ? 'Starting…' : mode === 'compare' ? 'Run comparison' : 'Run backtest'}
            </Button>
          </div>
        </form>
        {error && (
          <Alert variant="destructive" className="mt-4">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
      </CardContent>
    </Card>
  )
}

function JobStatus({ job }: { job: BacktestJob }) {
  const [tokenState] = useApiToken()
  const [cancelling, setCancelling] = useState(false)
  const steps = job.steps_total ?? 0
  const stepFrac = job.sessions_total > 0 ? job.sessions_done / job.sessions_total : 0
  const frac = steps > 0 ? ((job.steps_done ?? 0) + stepFrac) / steps : stepFrac
  const active = job.status === 'running' || job.status === 'preparing'
  if (job.status === 'cancelled') {
    return <p className="text-muted-foreground text-sm" data-testid="backtest-cancelled">The last {job.kind === 'compare' ? 'comparison' : 'backtest'} was cancelled.</p>
  }
  if (job.status === 'failed') {
    return (
      <Alert variant="destructive">
        <AlertTitle>Backtest failed</AlertTitle>
        <AlertDescription>{job.error}</AlertDescription>
      </Alert>
    )
  }
  if (!active) return null
  return (
    <Card className="py-4" data-testid="backtest-progress">
      <CardContent className="space-y-2 px-5">
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span className="font-medium">
            {job.status === 'preparing' ? 'Downloading history…'
              : job.kind === 'compare' ? `Comparing ${job.compare?.variants.map(variantLabel).join(', ') || 'AI gate'}`
              : `Replaying ${job.request.from} → ${job.request.to}${job.request.profile ? ` · ${variantLabel(job.request.profile)}` : ''}`}
          </span>
          <span className="flex items-center gap-3">
            <span className="text-muted-foreground tabular-nums">
              {steps > 0 && `${Math.min((job.steps_done ?? 0) + 1, steps)} of ${steps}: ${job.step ?? ''} · `}
              {job.sessions_total > 0 ? `${job.sessions_done} / ${job.sessions_total} sessions` : 'starting'}
            </span>
            <Button size="sm" variant="outline" className="h-7" disabled={cancelling || !tokenOf(tokenState)}
              onClick={async () => {
                setCancelling(true)
                try {
                  await cancelBacktest(tokenOf(tokenState))
                } catch {
                  /* finished meanwhile */
                } finally {
                  setCancelling(false)
                }
              }}>
              {cancelling ? <Loader2 className="animate-spin" /> : <Square />} Cancel
            </Button>
          </span>
        </div>
        <div className="bg-muted h-1.5 overflow-hidden rounded-full">
          <div className="bg-info h-full rounded-full transition-[width] duration-500" style={{ width: `${Math.max(frac * 100, 2)}%` }} />
        </div>
      </CardContent>
    </Card>
  )
}

function RunsTable({ runs, selected, onSelect }: { runs: BacktestSummary[]; selected?: string; onSelect: (id: string) => void }) {
  if (runs.length === 0) return <Empty>No backtests yet. Run one above, or use make backtest.</Empty>
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Run</TableHead>
          <TableHead>Range</TableHead>
          <TableHead className="text-right">Start → End</TableHead>
          <TableHead className="text-right">Trades</TableHead>
          <TableHead className="text-right">Win rate</TableHead>
          <TableHead className="text-right">Max DD</TableHead>
          <TableHead className="text-right">Net P&L</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {runs.map((r) => (
          <TableRow key={r.id} data-state={r.id === selected ? 'selected' : undefined} className="cursor-pointer"
            onClick={() => onSelect(r.id)}>
            <TableCell>
              <div className="flex items-center gap-2 font-medium">
                {r.name || r.id}
                {r.profile && <Badge variant="outline" className="text-[11px]">{variantLabel(r.profile)}</Badge>}
              </div>
              <div className="text-muted-foreground text-xs">
                {etShort(r.created_at)}
                {r.strategy_id && <> · {strategyLabel(r.strategy_id)}</>}
              </div>
            </TableCell>
            <TableCell className="text-xs tabular-nums">{r.from} → {r.to}</TableCell>
            <TableCell className="text-right text-xs tabular-nums">
              {usd(r.metrics.starting_capital_cents)} → <span className="font-medium">{usd(r.metrics.final_equity_cents)}</span>
            </TableCell>
            <TableCell className="text-right tabular-nums">{r.metrics.trades}</TableCell>
            <TableCell className="text-right tabular-nums">{r.metrics.trades ? `${Math.round(r.metrics.win_rate * 100)}%` : '—'}</TableCell>
            <TableCell className="text-right tabular-nums">{usd(r.metrics.max_drawdown_cents)}</TableCell>
            <TableCell className="text-right">
              <Pnl cents={r.metrics.net_pnl_cents} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function CapitalSummary({ m }: { m: BacktestMetrics }) {
  const bh = m.buy_hold_return_pct
  return (
    <Card className="py-5" data-testid="capital-summary">
      <CardContent className="grid items-center gap-6 px-5 sm:grid-cols-[1fr_auto_1fr_1fr]">
        <div>
          <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">Starting capital</div>
          <div className="text-2xl font-semibold tracking-tight tabular-nums">{usd(m.starting_capital_cents)}</div>
        </div>
        <ArrowRight className="text-muted-foreground hidden size-5 sm:block" aria-hidden />
        <div>
          <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">Ending capital</div>
          <div className="text-3xl font-semibold tracking-tight tabular-nums">{usd(m.final_equity_cents)}</div>
        </div>
        <div className="sm:text-right">
          <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{m.net_pnl_cents >= 0 ? 'You would have made' : 'You would have lost'}</div>
          <div className="text-2xl font-semibold tracking-tight">
            <Pnl cents={m.net_pnl_cents} />
          </div>
          <div className="text-muted-foreground text-sm tabular-nums">{pct(m.return_pct)} after fees and slippage</div>
        </div>
        {bh !== undefined && (
          <p className="text-muted-foreground border-t pt-3 text-sm sm:col-span-4">
            Buying and holding the same stocks (equal weight, no costs) would have {(m.buy_hold_pnl_cents ?? 0) >= 0 ? 'made' : 'lost'}{' '}
            <span className="text-foreground font-medium tabular-nums">{usd(Math.abs(m.buy_hold_pnl_cents ?? 0))} ({pct(bh)})</span>.
            {m.trades === 0 && ' The strategy made no trades, so the account stayed in cash.'}
          </p>
        )}
      </CardContent>
    </Card>
  )
}

function MetricsStrip({ m }: { m: BacktestMetrics }) {
  return (
    <KpiGroup className="lg:grid-cols-4">
      <Kpi label="Win rate" value={m.trades ? `${Math.round(m.win_rate * 100)}%` : '—'} sub={`${m.wins} wins · ${m.losses} losses`} />
      <Kpi label="Profit factor" value={m.losses ? m.profit_factor.toFixed(2) : m.wins ? '∞' : '—'} sub={`Expectancy ${usd(m.expectancy_cents, true)} / trade`} />
      <Kpi label="Max drawdown" value={usd(m.max_drawdown_cents)} sub={`${m.max_drawdown_pct.toFixed(2)}% from peak`} />
      <Kpi label="Trades" value={m.trades} sub={`${m.signals} entry signals · ${m.entries_rejected} blocked by risk`} />
    </KpiGroup>
  )
}

function Breakdown({ title, items, money }: { title: string; items: Record<string, number>; money?: boolean }) {
  const entries = Object.entries(items).sort((a, b) => (money ? a[1] - b[1] : b[1] - a[1]))
  return (
    <div className="space-y-2">
      <div className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{title}</div>
      {entries.length === 0 ? (
        <p className="text-muted-foreground text-sm">None</p>
      ) : (
        <dl className="divide-y text-sm">
          {entries.map(([k, v]) => (
            <div key={k} className="flex items-center justify-between gap-4 py-1.5">
              <dt className={money ? 'font-mono' : ''}>{money ? k : human(k)}</dt>
              <dd className="tabular-nums">{money ? <Pnl cents={v} /> : v}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}

const assumptionLabels: Record<string, string> = {
  ai: 'Local AI', quote_model: 'Quote model', slippage_bps: 'Slippage', sell_fee_bps: 'Sell-side fees', commission_cents: 'Commission',
  partial_fills: 'Partial fills', starting_capital: 'Starting capital', eod_exit_minutes: 'End-of-day exit', stop_check: 'Stop check',
  history_sessions: 'Warm-up history (sessions)',
}

function assumptionValue(k: string, v: string | number | boolean): string {
  if (typeof v === 'boolean') return v ? 'Yes' : 'No'
  if (k === 'starting_capital' || k === 'commission_cents') return usd(Number(v))
  if (k.endsWith('_bps')) return `${v} bps`
  if (k === 'eod_exit_minutes') return `${v} min before close`
  return String(v)
}

function topReason(m: Record<string, number>): string {
  const top = Object.entries(m).sort((a, b) => b[1] - a[1])[0]
  return top ? `${human(top[0])} (${top[1]}×)` : '—'
}

function SymbolTable({ r }: { r: BacktestResult }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Symbol</TableHead>
          <TableHead className="text-right">Stock move</TableHead>
          <TableHead className="text-right">Strategy P&L</TableHead>
          <TableHead className="text-right">Bars</TableHead>
          <TableHead className="text-right">Usable bar closes</TableHead>
          <TableHead className="text-right">Entry signals</TableHead>
          <TableHead>Most common blocker</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {r.request.symbols.map((sym) => {
          const d = r.diagnostics?.[sym]
          const bh = r.buy_hold?.[sym]
          const blocker = !d || d.bars_in_range === 0 ? 'No price data (download history)'
            : d.evaluated === 0 ? `Data unusable: ${topReason(d.skipped)}`
            : d.entry_signals > 0 && Object.keys(d.risk_blocked ?? {}).length > 0 ? `Signals blocked by risk: ${topReason(d.risk_blocked ?? {})}`
            : topReason(d.failed_checks)
          return (
            <TableRow key={sym}>
              <TableCell className="font-mono font-medium">{sym}</TableCell>
              <TableCell className="text-right tabular-nums">{bh ? pct(bh.return_pct) : '—'}</TableCell>
              <TableCell className="text-right"><Pnl cents={r.metrics.pnl_by_symbol_cents[sym] ?? 0} /></TableCell>
              <TableCell className="text-right tabular-nums">{d?.bars_in_range.toLocaleString() ?? 0}</TableCell>
              <TableCell className="text-right tabular-nums">{d ? `${d.evaluated.toLocaleString()} / ${d.scans.toLocaleString()}` : '—'}</TableCell>
              <TableCell className="text-right tabular-nums">{d?.entry_signals ?? 0}</TableCell>
              <TableCell className="text-muted-foreground text-xs">{blocker}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

function RunDetail({ id }: { id: string }) {
  const load = useCallback((signal: AbortSignal) => getBacktest(id, signal), [id])
  const res = usePolling(load, 300_000)
  if (res.kind === 'loading') return <Skeleton className="h-96 w-full" />
  if (res.kind === 'error') return <p className="text-muted-foreground text-sm">{res.message}</p>
  const r: BacktestResult = res.data
  const m = r.metrics
  return (
    <div className="space-y-6" data-testid="backtest-detail">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h2 className="text-lg font-semibold tracking-tight">{r.name || r.id}</h2>
          <p className="text-muted-foreground text-sm">
            {r.request.from} → {r.request.to} · {m.sessions} sessions · {r.timeframe} {r.feed.toUpperCase()} bars ·{' '}
            {r.assumptions.limits_scaled ? 'risk limits scaled to capital · ' : ''}
            {r.request.profile ? `${variantLabel(r.request.profile)} profile · ` : ''}
            <span className="font-mono">{r.request.symbols.join(' ')}</span>
          </p>
        </div>
        <div className="flex gap-2">
          <Badge variant="outline" title={strategyName(r.strategy_id)}>
            {strategyLabel(r.strategy_id)}
            {(r.strategies?.length ?? 1) === 1 && <span className="text-muted-foreground font-mono">v{r.strategy_version}</span>}
          </Badge>
          <Badge variant="outline" className="font-mono" title="Same data, parameters and assumptions give the same fingerprint">
            #{r.fingerprint}
          </Badge>
        </div>
      </div>
      {r.warnings.length > 0 && (
        <Alert>
          <AlertTitle>Heads up</AlertTitle>
          <AlertDescription>
            <ul className="list-disc pl-4">
              {r.warnings.map((w) => <li key={w}>{w}</li>)}
            </ul>
          </AlertDescription>
        </Alert>
      )}
      <CapitalSummary m={m} />
      <MetricsStrip m={m} />
      <div className="grid gap-6 xl:grid-cols-3">
        <Card className="xl:col-span-2">
          <CardHeader>
            <CardTitle>Equity curve</CardTitle>
            <CardDescription>Strategy account value (solid), buy and hold of the same stocks (dashed) and starting capital (dotted).</CardDescription>
          </CardHeader>
          <CardContent>
            {r.equity.length < 2 ? (
              <Empty>Not enough points to draw a curve.</Empty>
            ) : (
              <EquityCurve points={r.equity.map((p) => ({ time: p.time, cents: p.equity_cents }))} height={400}
                baselineCents={m.starting_capital_cents}
                compare={r.benchmark?.map((p) => ({ time: p.time, cents: p.equity_cents }))} />
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>Breakdown</CardTitle>
            <CardDescription>Why trades closed and why entries were blocked.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-5">
            <Breakdown title="Exits" items={m.exit_reasons} />
            <Breakdown title="Blocked entries" items={m.rejection_reasons} />
            {!r.diagnostics && <Breakdown title="P&L by symbol" items={m.pnl_by_symbol_cents} money />}
          </CardContent>
        </Card>
      </div>
      {(r.strategies?.length ?? 0) > 1 && (
        <Card>
          <CardHeader>
            <CardTitle>By strategy</CardTitle>
            <CardDescription>Closed trades split by the strategy that opened them. Both shared one account and one risk engine.</CardDescription>
          </CardHeader>
          <CardContent>
            <StrategyResultsTable rows={rowsFromGroups(m.by_strategy)} empty="No closed trades in this run." />
          </CardContent>
        </Card>
      )}
      {r.diagnostics && (
        <Card>
          <CardHeader>
            <CardTitle>Per symbol</CardTitle>
            <CardDescription>How each stock moved, what the strategy did with it, and the entry rule that most often said no.</CardDescription>
          </CardHeader>
          <CardContent>
            <SymbolTable r={r} />
          </CardContent>
        </Card>
      )}
      <Card>
        <CardHeader>
          <CardTitle>Trades</CardTitle>
          <CardDescription>
            {m.trades} closed trades · fees {usd(m.fees_cents)} · avg win {usd(m.avg_win_cents)} · avg loss {usd(m.avg_loss_cents)}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <TradesTable items={[...r.trades].reverse()} journal={false} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Assumptions</CardTitle>
          <CardDescription>Recorded with the run so results can be reproduced. Computed in {(r.duration_ms / 1000).toFixed(1)} s.</CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-x-8 text-sm md:grid-cols-2">
            {Object.entries(r.assumptions).sort().map(([k, v]) => (
              <div key={k} className="flex items-start justify-between gap-4 border-b py-2">
                <dt className="text-muted-foreground shrink-0">{assumptionLabels[k] ?? human(k)}</dt>
                <dd className="text-right font-medium">{assumptionValue(k, v)}</dd>
              </div>
            ))}
            <div className="flex items-start justify-between gap-4 border-b py-2">
              <dt className="text-muted-foreground">Params hash</dt>
              <dd className="font-mono text-xs">{r.params_hash}</dd>
            </div>
          </dl>
        </CardContent>
      </Card>
    </div>
  )
}

type Selection = { kind: 'run' | 'compare'; id: string }

export function BacktestPage() {
  const list = usePolling(getBacktests, 3_000)
  const [selected, setSelected] = useState<Selection>()
  const [started, setStarted] = useState<BacktestJob>()
  const data = list.kind === 'ready' ? list.data : undefined
  // Until the next poll reports it, show the job we just started.
  const job = started && data?.current?.id !== started.id ? started : (data?.current ?? null)
  const comparisons = data?.comparisons ?? []
  // Selection defaults to the newest result of the latest job's kind, so a
  // finished run or comparison shows up by itself.
  const fallback: Selection | undefined = job?.kind === 'compare' && comparisons[0]
    ? { kind: 'compare', id: comparisons[0].id }
    : data?.runs[0] ? { kind: 'run', id: data.runs[0].id } : comparisons[0] ? { kind: 'compare', id: comparisons[0].id } : undefined
  const shown = selected ?? fallback
  // The list follows what is shown until a tab is picked by hand.
  const [pickedTab, setPickedTab] = useState<Selection['kind']>()
  const listTab = comparisons.length === 0 ? 'run' : (pickedTab ?? shown?.kind ?? 'run')
  const onStarted = (j: BacktestJob) => {
    setStarted(j)
    setSelected(undefined)
    setPickedTab(undefined)
  }

  return (
    <div className="space-y-6">
      {list.kind === 'loading' && <Skeleton className="h-56 w-full" />}
      {list.kind === 'error' && <p className="text-muted-foreground text-sm">{list.message}</p>}
      {data && <NewRun list={{ ...data, current: job }} onStarted={onStarted} />}
      {job && <JobStatus job={job} />}
      {data && (
        <Card>
          <Tabs value={listTab} onValueChange={(v) => setPickedTab(v as Selection['kind'])}>
            <CardHeader>
              <CardTitle>Saved results</CardTitle>
              <CardDescription>
                {listTab === 'run'
                  ? 'Newest first; each replay of a comparison is saved here too. Select one to see its details.'
                  : 'Risk profiles and settings side by side, with walk-forward and AI-gate checks. Newest first.'}
              </CardDescription>
              {comparisons.length > 0 && (
                <CardAction>
                  <TabsList>
                    <TabsTrigger value="run">Runs</TabsTrigger>
                    <TabsTrigger value="compare">Comparisons</TabsTrigger>
                  </TabsList>
                </CardAction>
              )}
            </CardHeader>
            <CardContent className="mt-2">
              <TabsContent value="run">
                <RunsTable runs={data.runs} selected={shown?.kind === 'run' ? shown.id : undefined} onSelect={(id) => setSelected({ kind: 'run', id })} />
              </TabsContent>
              <TabsContent value="compare">
                <ComparisonsTable items={comparisons} selected={shown?.kind === 'compare' ? shown.id : undefined}
                  onSelect={(id) => setSelected({ kind: 'compare', id })} />
              </TabsContent>
            </CardContent>
          </Tabs>
        </Card>
      )}
      {shown?.kind === 'run' && <RunDetail key={shown.id} id={shown.id} />}
      {shown?.kind === 'compare' && (
        <ComparisonDetail key={shown.id} id={shown.id} onOpenRun={(id) => (setSelected({ kind: 'run', id }), setPickedTab('run'))} />
      )}
    </div>
  )
}
