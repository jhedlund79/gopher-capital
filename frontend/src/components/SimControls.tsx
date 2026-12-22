import { OctagonX, Pause, Play, Power } from 'lucide-react'
import { useState } from 'react'

import { ApiTokenField } from '@/components/ApiTokenField'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { rememberManualToken, tokenOf, useApiToken, type TokenState } from '@/lib/token'
import { controlSimulation, type SimAction } from '@/services/api'
import type { SimulationView } from '@/types/api'


/** Start, pause, resume and emergency-stop the simulation. The API token is
 * provided by the local backend (see useApiToken). */
export function SimControls({ view, onChange, auth }: { view?: SimulationView; onChange?: () => void; auth?: TokenState }) {
  const [own, setToken] = useApiToken()
  const tokenState = auth ?? own // the page owns the token field when it passes one
  const token = tokenOf(tokenState)
  const [busy, setBusy] = useState<SimAction | null>(null)
  const [error, setError] = useState('')
  const [done, setDone] = useState('')
  const status = view?.session?.status
  const active = status === 'running' || status === 'paused'

  const [continuous, setContinuous] = useState(false)
  const run = async (action: SimAction) => {
    setBusy(action)
    setError('')
    setDone('')
    try {
      await controlSimulation(action, token, 'dashboard', { continuous: action === 'start' && continuous })
      rememberManualToken(tokenState)
      setDone(`${action.replace('-', ' ')}: done`)
      onChange?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(null)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Simulation controls</CardTitle>
        <CardDescription>
          {active ? `The session is ${status}. ` : 'No session is running. '}Emergency stop closes every position.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!auth && <ApiTokenField state={tokenState} onChange={setToken} />}
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {done && <p className="text-muted-foreground text-sm capitalize">{done}</p>}
        {!active && (
          <div className="flex items-start justify-between gap-4 rounded-md border p-3">
            <div className="space-y-0.5">
              <Label htmlFor="sim-continuous">Run continuously</Label>
              <p className="text-muted-foreground text-xs">
                No planned end: the session keeps trading day after day until you end it. Off runs the 30-day research session.
              </p>
            </div>
            <Switch id="sim-continuous" checked={continuous} onCheckedChange={setContinuous} />
          </div>
        )}
      </CardContent>
      <CardFooter className="mt-auto flex flex-wrap gap-2">
        {!active && (
          <Button disabled={!token || busy !== null} onClick={() => run('start')}>
            <Play /> {continuous ? 'Start continuous session' : 'Start 30-day simulation'}
          </Button>
        )}
        {status === 'running' && (
          <Button variant="outline" disabled={!token || busy !== null} onClick={() => run('pause')}>
            <Pause /> Pause entries
          </Button>
        )}
        {status === 'paused' && (
          <Button variant="outline" disabled={!token || busy !== null} onClick={() => run('resume')}>
            <Play /> Resume
          </Button>
        )}
        {active && (
          <Dialog>
            <DialogTrigger asChild>
              <Button variant="destructive-outline" disabled={!token || busy !== null}>
                <OctagonX /> Emergency stop
              </Button>
            </DialogTrigger>
            <DialogContent>
              <DialogHeader>
                <DialogTitle>Emergency stop?</DialogTitle>
                <DialogDescription>
                  This pauses the simulation, cancels every working order and closes every open position at market. You can resume
                  afterwards.
                </DialogDescription>
              </DialogHeader>
              <DialogFooter>
                <DialogClose asChild>
                  <Button variant="outline">Cancel</Button>
                </DialogClose>
                <DialogClose asChild>
                  <Button variant="destructive" onClick={() => run('emergency-stop')}>
                    Stop and close positions
                  </Button>
                </DialogClose>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        )}
        {active && (
          <Button variant="ghost" disabled={!token || busy !== null} onClick={() => run('stop')} title="Only once every position is closed">
            <Power /> End session
          </Button>
        )}
      </CardFooter>
    </Card>
  )
}
