import { Loader2, Save } from 'lucide-react'
import { useEffect, useState } from 'react'

import { RegimeBadge } from '@/components/RegimeCard'
import { HEURISTIC_NOTE } from '@/components/NewsPanel'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { rememberManualToken, tokenOf, type TokenState } from '@/lib/token'
import { getMarketContext, saveMarketContextSettings } from '@/services/marketContext'
import type { MarketContext, NewsConfig, RegimeConfig } from '@/types/marketContext'

function NumField({ id, label, help, value, step = 1, onChange }: {
  id: string
  label: string
  help: string
  value: number
  step?: number
  onChange: (v: number) => void
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} type="number" inputMode="decimal" step={step} value={Number.isNaN(value) ? '' : value}
        onChange={(e) => onChange(e.target.value === '' ? NaN : Number(e.target.value))} className="tabular-nums" />
      <p className="text-muted-foreground text-xs">{help}</p>
    </div>
  )
}

function ToggleRow({ id, label, help, checked, onChange }: { id: string; label: string; help: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <div className="flex items-start justify-between gap-4">
      <div className="space-y-0.5">
        <Label htmlFor={id}>{label}</Label>
        <p className="text-muted-foreground text-xs">{help}</p>
      </div>
      <Switch id={id} checked={checked} onCheckedChange={onChange} />
    </div>
  )
}

/** Settings: market regime filter and news/earnings awareness. */
export function MarketFiltersCard({ token }: { token: TokenState }) {
  const [mc, setMC] = useState<MarketContext | null>(null)
  const [rc, setRC] = useState<RegimeConfig | null>(null)
  const [nc, setNC] = useState<NewsConfig | null>(null)
  const [busy, setBusy] = useState(false)
  const [status, setStatus] = useState('')
  const apply = (v: MarketContext) => {
    setMC(v)
    setRC(v.regime_config)
    setNC(v.news_config)
  }
  useEffect(() => {
    getMarketContext().then(apply, (e: unknown) => setStatus(e instanceof Error ? e.message : String(e)))
  }, [])
  if (!mc || !rc || !nc) return status ? <p className="text-sm">{status}</p> : <Skeleton className="h-72 w-full" />

  const dirty = JSON.stringify(rc) !== JSON.stringify(mc.regime_config) || JSON.stringify(nc) !== JSON.stringify(mc.news_config)
  const r = (patch: Partial<RegimeConfig>) => (setRC({ ...rc, ...patch }), setStatus(''))
  const n = (patch: Partial<NewsConfig>) => (setNC({ ...nc, ...patch }), setStatus(''))
  const save = async () => {
    setBusy(true)
    setStatus('')
    try {
      const v = await saveMarketContextSettings({ regime: rc, news: nc }, tokenOf(token))
      rememberManualToken(token)
      apply(v)
      setStatus('Saved. Applied to the next entry.')
    } catch (e) {
      setStatus(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card data-testid="market-filters">
      <CardHeader>
        <CardTitle>Market filters</CardTitle>
        <CardDescription>
          Deterministic context checks in front of every new entry. They can block or shrink an entry, never enlarge one, and never delay an exit.
          The same regime rules run in backtests.
        </CardDescription>
        <CardAction><RegimeBadge level={mc.regime.level} /></CardAction>
      </CardHeader>
      <CardContent className="grid gap-8 lg:grid-cols-2">
        <section className="space-y-4" aria-label="Market regime">
          <ToggleRow id="regime-on" label="Market regime filter" checked={rc.enabled} onChange={(v) => r({ enabled: v })}
            help="Classify the market as risk-on, neutral or risk-off from index ETF daily EMAs and today's drawdown." />
          <ToggleRow id="regime-qqq" label="Also watch QQQ" checked={rc.symbols.includes('QQQ')} onChange={(v) => r({ symbols: v ? ['SPY', 'QQQ'] : ['SPY'] })}
            help="SPY is always used. With QQQ the worse of the two wins." />
          <Separator />
          <div className="grid gap-4 sm:grid-cols-2">
            <NumField id="regime-fast" label="Fast EMA (days)" help="Default 20" value={rc.fast_ema} onChange={(v) => r({ fast_ema: v })} />
            <NumField id="regime-slow" label="Slow EMA (days)" help="Default 50" value={rc.slow_ema} onChange={(v) => r({ slow_ema: v })} />
            <NumField id="regime-dd" label="Risk-off drawdown (%)" step={0.05} value={rc.risk_off_drawdown_pct}
              help="Drop from the higher of yesterday's close and today's high" onChange={(v) => r({ risk_off_drawdown_pct: v })} />
            <NumField id="regime-caution" label="Caution drawdown (%)" step={0.05} value={rc.caution_drawdown_pct}
              help="Smaller drop that turns risk-on into neutral" onChange={(v) => r({ caution_drawdown_pct: v })} />
          </div>
          <div className="space-y-2">
            <Label>When risk-off</Label>
            <ToggleGroup type="single" variant="outline" value={rc.risk_off_action} onValueChange={(v) => v && r({ risk_off_action: v as RegimeConfig['risk_off_action'] })}>
              <ToggleGroupItem value="block" className="data-[state=on]:bg-foreground data-[state=on]:text-background px-4">Block entries</ToggleGroupItem>
              <ToggleGroupItem value="shrink" className="data-[state=on]:bg-foreground data-[state=on]:text-background px-4">Shrink size</ToggleGroupItem>
            </ToggleGroup>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <NumField id="regime-offsize" label="Risk-off size (%)" value={rc.risk_off_size_pct}
              help={rc.risk_off_action === 'shrink' ? 'Share of the normal risk and position budget' : 'Used only with “Shrink size”'} onChange={(v) => r({ risk_off_size_pct: v })} />
            <NumField id="regime-neutral" label="Neutral size (%)" value={rc.neutral_size_pct}
              help="100 = full size. Also used when there is not enough index data" onChange={(v) => r({ neutral_size_pct: v })} />
          </div>
        </section>
        <section className="space-y-4" aria-label="News and earnings">
          <ToggleRow id="news-on" label="News and earnings awareness" checked={nc.enabled} onChange={(v) => n({ enabled: v })}
            help={`Fetch recent Alpaca headlines for watched symbols (read-only, cached). ${mc.news_available ? '' : 'Needs Alpaca API keys in .env.'}`} />
          <ToggleRow id="news-skip" label="Skip new entries on earnings day" checked={nc.skip_earnings_day} onChange={(v) => n({ skip_earnings_day: v })}
            help={HEURISTIC_NOTE} />
          <Separator />
          <div className="grid gap-4 sm:grid-cols-2">
            <NumField id="news-refresh" label="Refresh every (min)" help="Per symbol, 5–240" value={nc.refresh_minutes} onChange={(v) => n({ refresh_minutes: v })} />
            <NumField id="news-lookback" label="Lookback (hours)" help="12–168" value={nc.lookback_hours} onChange={(v) => n({ lookback_hours: v })} />
            <NumField id="news-major" label="Major news at (headlines/24h)" help="Flag only; never blocks" value={nc.major_news_count} onChange={(v) => n({ major_news_count: v })} />
            <NumField id="news-ai" label="Headlines sent to local AI" help="Titles only, 0–10. Never keys or balances" value={nc.ai_headlines} onChange={(v) => n({ ai_headlines: v })} />
          </div>
        </section>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
        <Button size="sm" onClick={save} disabled={!dirty || busy || !tokenOf(token)}>
          {busy ? <Loader2 className="animate-spin" /> : <Save />} Save
        </Button>
        <span className="text-muted-foreground ml-auto text-xs">{status ? <span className="text-foreground font-medium">{status}</span> : dirty ? 'Unsaved changes' : 'Stored in the database'}</span>
      </CardFooter>
    </Card>
  )
}
