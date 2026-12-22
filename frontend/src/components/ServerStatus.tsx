import { Loader2, RefreshCw, ServerOff, WifiOff } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'

export type Reachability = 'checking' | 'up' | 'down'

/** True when the backend answered /health with its own JSON (200, or 503 =
 * degraded but running). A proxy error page or a network error is "down". */
export async function probeServer(signal?: AbortSignal): Promise<boolean> {
  try {
    const res = await fetch('/api/v1/health', { signal, cache: 'no-store' })
    if (res.status !== 200 && res.status !== 503) return false
    const body = (await res.json()) as { status?: string }
    return typeof body?.status === 'string'
  } catch {
    return false
  }
}

/** Watches whether the backend is reachable: every 30 s while up, every 5 s
 * while down, and right away when the browser goes back online. */
export function useServerReachable(): { state: Reachability; everUp: boolean; offline: boolean; retry: () => void } {
  const [state, setState] = useState<Reachability>('checking')
  const [everUp, setEverUp] = useState(false)
  const [offline, setOffline] = useState(() => typeof navigator !== 'undefined' && navigator.onLine === false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const ctrl = useRef<AbortController>(undefined)
  const again = useRef<() => void>(() => undefined)

  const check = useCallback(() => {
    clearTimeout(timer.current)
    ctrl.current?.abort()
    const c = new AbortController()
    ctrl.current = c
    void probeServer(c.signal).then((ok) => {
      if (c.signal.aborted) return
      setState(ok ? 'up' : 'down')
      if (ok) setEverUp(true)
      timer.current = setTimeout(() => again.current(), ok ? 30_000 : 5_000)
    })
  }, [])

  useEffect(() => {
    again.current = check
    check()
    const on = () => {
      setOffline(false)
      check()
    }
    const off = () => setOffline(true)
    window.addEventListener('online', on)
    window.addEventListener('offline', off)
    return () => {
      clearTimeout(timer.current)
      ctrl.current?.abort()
      window.removeEventListener('online', on)
      window.removeEventListener('offline', off)
    }
  }, [check])

  const retry = useCallback(() => {
    setState('checking')
    check()
  }, [check])
  return { state, everUp, offline, retry }
}

function StartHelp() {
  return (
    <div className="space-y-2 text-sm">
      <p>Start it from the gopher-capital folder in Terminal:</p>
      <pre className="bg-muted/60 rounded-md border px-3 py-2 font-mono text-xs">make dev</pre>
      <p className="text-muted-foreground text-xs">
        If it should start at login, check the launchd agents with <code className="font-mono">make agents-status</code> (logs in{' '}
        <code className="font-mono">~/Library/Logs/GopherCapital</code>).
      </p>
    </div>
  )
}

/** Shows the page while the backend answers; a full-page "server
 * unreachable" state when it never did (e.g. the installed app opened
 * offline); a banner over the last data when it stops answering. */
export function ServerGate({ children }: { children: ReactNode }) {
  const { state, everUp, offline, retry } = useServerReachable()
  const retryButton = (
    <Button variant="outline" size="sm" onClick={retry} disabled={state === 'checking'}>
      {state === 'checking' ? <Loader2 className="animate-spin" /> : <RefreshCw />} Try again
    </Button>
  )
  if (state === 'down' && !everUp) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center" data-testid="server-unreachable">
        <Card className="w-full max-w-lg">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              {offline ? <WifiOff className="size-5" /> : <ServerOff className="size-5" />} Server unreachable
            </CardTitle>
            <CardDescription>
              {offline
                ? 'This computer is offline. The dashboard needs the Gopher Capital server on this computer; it shows no cached trading data.'
                : 'The Gopher Capital server on this computer is not answering, so there is no data to show. Nothing is cached: what you see when it is back is live.'}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <StartHelp />
            <div className="flex items-center gap-3">
              {retryButton}
              <span className="text-muted-foreground text-xs">Retrying every few seconds…</span>
            </div>
          </CardContent>
        </Card>
      </div>
    )
  }
  return (
    <>
      {state === 'down' && (
        <Alert className="mb-4" role="alert" data-testid="server-unreachable-banner">
          <ServerOff />
          <AlertTitle>Server unreachable</AlertTitle>
          <AlertDescription>
            <div className="flex w-full flex-wrap items-center justify-between gap-3">
              <span>The figures below are from before the connection was lost and are not updating. Retrying every few seconds.</span>
              {retryButton}
            </div>
          </AlertDescription>
        </Alert>
      )}
      {children}
    </>
  )
}
