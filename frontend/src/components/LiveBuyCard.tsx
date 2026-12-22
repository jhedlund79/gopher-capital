import { Lock, ShieldAlert, ShoppingCart } from 'lucide-react'
import { useCallback, useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { Field, FormDialog } from '@/components/FormDialog'
import { liveStatus } from '@/components/LiveTradingCard'
import { Pnl } from '@/components/sim'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useKept } from '@/hooks/useKept'
import { usePolling } from '@/hooks/usePolling'
import { num, usd } from '@/lib/format'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { need } from '@/lib/utils'
import { buyLive, getLive, sellLive } from '@/services/live'
import { once } from '@/services/request'
import type { PositionView } from '@/types/api'
import type { LiveOrder } from '@/types/live'

const loadLive = (s: AbortSignal) => getLive(s)
const link = 'font-medium underline underline-offset-4'

function BuyDialog({ dry, cap, token, onDone, onClose }: { dry: boolean; cap: number; token: string; onDone: (o: LiveOrder) => void; onClose: () => void }) {
  const [run] = useState(once)
  const [symbol, setSymbol] = useState('')
  const [amount, setAmount] = useState('')
  const sym = symbol.trim().toUpperCase()
  const cents = Math.round(num(amount, 0) * 100)
  const what = sym && cents >= 100 ? `Buy ${usd(cents)} of ${sym}` : 'Buy now'
  return (
    <FormDialog title={dry ? 'Buy a stock (dry run)' : 'Buy a stock with real money'} submit={what} onClose={onClose}
      description={dry ? 'Dry run: the order is checked and logged, but not sent.' : 'This sends a real order to your Alpaca live account right away, at the current market price.'}
      onSubmit={async () => {
        need(sym !== '', 'Enter a ticker.')
        need(cents >= 100, 'Enter an amount of $1 or more.')
        onDone(await run((id) => buyLive({ request_id: id, symbol: sym, amount_cents: cents }, token)))
      }}>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field id="l-symbol" label="Ticker"><Input id="l-symbol" className="font-mono uppercase" autoComplete="off" maxLength={10} value={symbol} onChange={(e) => setSymbol(e.target.value)} /></Field>
        <Field id="l-amount" label="Amount ($)"><Input id="l-amount" inputMode="decimal" autoComplete="off" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
      </div>
      <div className="text-muted-foreground space-y-2 text-sm">
        <p>No stop order protects it, and the daily loss limit does not sell it. It stays overnight until you sell it here. Only an emergency stop, or the weekly or drop-from-peak loss limit, sells it for you.</p>
        <p>It uses none of the strategy&apos;s position slots or trades a day, and the money the strategy may still invest stays free. They do share the {usd(cap)} real-money cap and your cash at Alpaca, and a loss on it counts towards the weekly and drop-from-peak loss limits but not the daily one. The strategy does not trade a stock you hold here.</p>
      </div>
    </FormDialog>
  )
}

/** Buying stocks by hand in the live account (D-072), behind the real-money lock. */
export function LiveBuyCard({ holdings, marketOpen }: { holdings: PositionView[]; marketOpen: boolean }) {
  const [n, setN] = useState(0)
  const [token, setToken] = useApiToken()
  const [open, setOpen] = useState<'buy' | { sell: string } | null>(null)
  const [note, setNote] = useState('')
  const load = useCallback(loadLive, [n]) // eslint-disable-line react-hooks/exhaustive-deps -- n forces a reload
  const { data: v } = useKept(usePolling(load, 15_000))
  if (!v) return null
  const s = liveStatus(v)
  const t = tokenOf(token)
  const done = (o: LiveOrder) => {
    rememberManualToken(token)
    setNote(o.status === 'dry_run' ? o.message : `Order for ${o.symbol} sent${o.qty ? `: ${o.filled_qty} of ${o.qty} shares filled so far` : ''}.`)
    setN((x) => x + 1)
  }
  const why = !marketOpen ? 'The market is closed.' : ''
  return (
    <Card data-testid="live-buy" className={s === 'armed' ? 'border-destructive border-2' : ''}>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">{s === 'armed' ? <ShieldAlert className="text-destructive size-4" /> : <Lock className="size-4" />} Buy stocks yourself, with real money</CardTitle>
        <CardDescription>
          {s === 'off' && <>Locked. It works once you switch the app to your live account (<a className={link} href="#/settings">Settings</a>). To buy with virtual money now, use <a className={link} href="#/portfolios">Paper portfolios</a>.</>}
          {s === 'dry_run' && 'Dry run: orders are checked and logged, but not sent.'}
          {s === 'disarmed' && <>Live trading is not armed. Arm it in <a className={link} href="#/settings">Settings</a> first.</>}
          {s === 'armed' && `Orders are real. At most ${usd(v.max_capital_cents)} can be invested in total, together with the strategy; your limit for one stock applies too.`}
        </CardDescription>
        <CardAction>
          {s === 'off' ? <Badge variant="outline" className="font-mono text-[11px] tracking-wider">LOCKED</Badge> : (
            <Button variant={s === 'armed' ? 'destructive' : 'default'} disabled={!t || !marketOpen || s === 'disarmed'} onClick={() => { setNote(''); setOpen('buy') }}><ShoppingCart /> Buy now</Button>
          )}
        </CardAction>
      </CardHeader>
      {s !== 'off' && (
        <CardContent className="space-y-4">
          {why && <p className="text-muted-foreground text-sm">{why}</p>}
          {note && <Alert><AlertDescription>{note}</AlertDescription></Alert>}
          {holdings.length > 0 && (
            <Table data-testid="live-holdings">
              <TableHeader>
                <TableRow>
                  <TableHead>You bought</TableHead>
                  <TableHead className="text-right">Value</TableHead>
                  <TableHead className="text-right">Result</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {holdings.map((p) => (
                  <TableRow key={p.symbol}>
                    <TableCell className="font-mono font-semibold">{p.symbol}</TableCell>
                    <TableCell className="text-right tabular-nums">{usd(p.market_value_cents)}</TableCell>
                    <TableCell className="text-right"><Pnl cents={p.unrealized_pnl_cents} /></TableCell>
                    <TableCell className="text-right"><Button variant="ghost" size="sm" aria-label={`Sell ${p.symbol}`} disabled={!t || !marketOpen} onClick={() => { setNote(''); setOpen({ sell: p.symbol }) }}>Sell</Button></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          <ApiTokenField state={token} onChange={setToken} />
        </CardContent>
      )}
      {open === 'buy' && <BuyDialog dry={s === 'dry_run'} cap={v.max_capital_cents} token={t} onDone={done} onClose={() => setOpen(null)} />}
      {open && open !== 'buy' && (
        <FormDialog title={`Sell all ${open.sell}?`} description="This sends a real sale of everything you hold in it, at the current market price." submit={`Sell ${open.sell}`} onClose={() => setOpen(null)}
          onSubmit={async () => done(await sellLive(open.sell, t))} />
      )}
    </Card>
  )
}
