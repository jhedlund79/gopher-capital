import { Loader2, Send } from 'lucide-react'
import { useState } from 'react'

import { friendlyError } from '@/components/LoadState'
import { Empty } from '@/components/sim'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { usePolling } from '@/hooks/usePolling'
import { etShort } from '@/lib/format'
import { tokenOf, useApiToken } from '@/lib/token'
import { getMonthlyReports, sendMonthSoFar } from '@/services/monthly'
import type { LiveEventType } from '@/types/api'

const NO_EVENTS: readonly LiveEventType[] = []

/** Monthly reports as they went to the phone (D-068). */
export function MonthlyReports() {
  const st = usePolling(getMonthlyReports, 60_000, NO_EVENTS)
  const [token] = useApiToken()
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  const [preview, setPreview] = useState('')

  const send = async () => {
    setBusy(true)
    setMsg('')
    try {
      const r = await sendMonthSoFar(tokenOf(token))
      const ch = r.channels ?? []
      setPreview(`${r.report.title}\n${r.report.text}`)
      setMsg(
        r.failed?.length ? 'Your phone service did not accept it. Check the ntfy topic in Settings → Alerts.'
          : ch.includes('ntfy') ? 'Sent to your phone.'
          : ch.length ? 'Phone alerts are not set up, or monthly reports are switched off there, so it only shows here. Set an ntfy topic in Settings → Alerts.'
          : 'The same report was sent a few minutes ago.',
      )
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card data-testid="monthly-reports">
      <CardHeader>
        <CardTitle>Monthly report</CardTitle>
        <CardDescription>
          Made on the 1st of each month, 10 AM New York time, and sent to your phone if an ntfy topic is set in Settings: the trading run, the long-term portfolio and the daily strategy, each next to its index. Your company stock is never in it.
        </CardDescription>
        <CardAction>
          <Button variant="outline" size="sm" onClick={() => void send()} disabled={busy || !tokenOf(token)}>
            {busy ? <Loader2 className="animate-spin" /> : <Send />} Send this month so far
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {msg && <p className="text-sm" role="status">{msg}</p>}
        {preview && <p className="bg-muted/40 rounded-md border p-3 text-sm whitespace-pre-line">{preview}</p>}
        {st.kind === 'loading' && <Skeleton className="h-24" />}
        {st.kind === 'error' && <p className="text-muted-foreground text-sm">{friendlyError(st.message)}</p>}
        {st.kind === 'ready' && st.data.reports.length === 0 && <Empty>The first report arrives on the 1st of next month.</Empty>}
        {st.kind === 'ready' &&
          st.data.reports.map((r) => (
            <div key={r.month} className="space-y-1.5 border-t pt-4 first:border-0 first:pt-0">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="font-medium">{r.report.title}</h3>
                <Badge variant="outline">{r.sent_at ? `${r.phone ? 'Sent to your phone' : 'Only shown here'}, ${etShort(r.sent_at)}` : 'Not on your phone yet'}</Badge>
              </div>
              <p className="text-muted-foreground text-sm whitespace-pre-line">{r.report.text}</p>
            </div>
          ))}
      </CardContent>
    </Card>
  )
}
