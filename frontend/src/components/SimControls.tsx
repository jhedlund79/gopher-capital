import { KeyRound, OctagonX, Pause, Play, Power } from 'lucide-react'
import { useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { controlSimulation, type SimAction } from '@/services/api'
import type { SimulationView } from '@/types/api'

const TOKEN_KEY = 'microtrader.apiToken'

/** Start, pause, resume and emergency-stop the simulation. The API token is
 * kept only in this browser tab's sessionStorage. */
export function SimControls({ view, onChange }: { view?: SimulationView; onChange?: () => void }) {
  const [token, setToken] = useState(() => sessionStorage.getItem(TOKEN_KEY) ?? '')
  const [busy, setBusy] = useState<SimAction | null>(null)
  const [error, setError] = useState('')
  const [done, setDone] = useState('')
  const status = view?.session?.status
  const active = status === 'running' || status === 'paused'

  const run = async (action: SimAction) => {
    setBusy(action)
    setError('')
    setDone('')
    try {
      await controlSimulation(action, token)
      sessionStorage.setItem(TOKEN_KEY, token)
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
          Every control needs the API token from your <code className="font-mono">.env</code>. It stays in this tab only.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="space-y-2">
          <Label htmlFor="api-token" className="flex items-center gap-2">
            <KeyRound className="size-4" /> API token
          </Label>
          <Input
            id="api-token"
            type="password"
            autoComplete="off"
            placeholder="API_TOKEN"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            className="max-w-sm font-mono"
          />
        </div>
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {done && <p className="text-muted-foreground text-sm capitalize">{done}</p>}
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        {!active && (
          <Button disabled={!token || busy !== null} onClick={() => run('start')}>
            <Play /> Start 30-day simulation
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
              <Button variant="destructive" disabled={!token || busy !== null}>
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
          <Button variant="ghost" disabled={!token || busy !== null} onClick={() => run('stop')}>
            <Power /> End session (book must be flat)
          </Button>
        )}
      </CardFooter>
    </Card>
  )
}
