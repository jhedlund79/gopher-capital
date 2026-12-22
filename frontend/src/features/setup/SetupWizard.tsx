import { Check, CheckCircle2, ChevronDown, Circle, CircleDashed, Copy, Loader2, RefreshCw, Rocket } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { navigate } from '@/hooks/useHashRoute'
import { ago } from '@/lib/format'
import { closeSetup, openSetup, setSetupDismissed, setupDismissed, useSetupOpen } from '@/lib/setup'
import { tokenOf, useApiToken } from '@/lib/token'
import { cn } from '@/lib/utils'
import { getAIStatus, sendTestAlert, syncMarketData } from '@/services/api'
import type { SetupStep } from '@/types/api'

import { refreshSetup, useSetupStatus } from './setupStatus'

/** A shell command with a copy button. */
export function Command({ cmd }: { cmd: string }) {
  const [copied, setCopied] = useState(false)
  const copy = () => {
    void navigator.clipboard?.writeText(cmd).then(
      () => {
        setCopied(true)
        setTimeout(() => setCopied(false), 1500)
      },
      () => undefined,
    )
  }
  return (
    <div className="bg-muted/60 flex items-center gap-2 rounded-md border px-3 py-1.5">
      <code className="flex-1 overflow-x-auto font-mono text-xs whitespace-pre">{cmd}</code>
      <Button variant="ghost" size="icon" className="size-6 shrink-0" onClick={copy} aria-label={`Copy: ${cmd}`}>
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </Button>
    </div>
  )
}

const restart = (
  <>
    Then restart the server: press Ctrl-C where <code className="font-mono">make dev</code> runs and start it again, or run{' '}
    <code className="font-mono">make install-agents</code> if it starts at login.
  </>
)

interface Fix {
  text: ReactNode
  commands?: string[]
  after?: ReactNode
  action?: 'sync' | 'settings' | 'test-alert'
}

/** Exact fix instructions per step. Commands run from the repository folder. */
export function fixFor(id: string, model: string): Fix {
  switch (id) {
    case 'api_token':
      return {
        text: 'Generate a token in .env (existing values are never changed):',
        commands: ['make env-sync'],
        after: restart,
      }
    case 'alpaca_keys':
      return {
        text: (
          <>
            Create free <strong>paper</strong> API keys at{' '}
            <a className="underline underline-offset-4" href="https://app.alpaca.markets/paper/dashboard/overview" target="_blank" rel="noreferrer">
              app.alpaca.markets
            </a>{' '}
            (Paper account → API Keys → Generate), then add them to <code className="font-mono">.env</code>. Never paste keys into the dashboard.
          </>
        ),
        commands: ['open -e .env', 'ALPACA_API_KEY=your-paper-key-id\nALPACA_SECRET_KEY=your-paper-secret'],
        after: restart,
      }
    case 'market_data':
      return {
        text: 'Run the read-only market check; it prints the exact problem (wrong keys, live instead of paper keys, no network):',
        commands: ['make market-check'],
        after: 'Fix what it reports, restart the server and re-check.',
      }
    case 'calendar':
      return {
        text: 'Fetch the trading calendar, bars and quotes for the watchlist now (the background sync also does this while the market is open):',
        commands: ['make market-check STORE=1'],
        action: 'sync',
      }
    case 'ollama':
      return {
        text: 'Install Ollama with Homebrew and start it. To have it (and Gopher Capital) start at every login, use the launchd agents instead of brew services:',
        commands: ['brew install ollama', 'make install-agents', '# or, just for now:\nollama serve'],
      }
    case 'ai_model':
      return model
        ? { text: 'Download the configured model (several GB, once):', commands: [`ollama pull ${model}`], after: 'Then check it answers correctly:', action: undefined }
        : {
            text: (
              <>
                Download a model and name it in <code className="font-mono">.env</code> as <code className="font-mono">OLLAMA_MODEL</code> (or pick it in
                Settings → Local AI):
              </>
            ),
            commands: ['ollama pull qwen3:8b', 'OLLAMA_MODEL=qwen3:8b'],
            after: restart,
          }
    case 'watchlist':
      return { text: 'Review the symbols the scanner evaluates and the simulation may trade.', action: 'settings' }
    case 'alerts':
      return { text: 'Turn on desktop notifications or phone push (ntfy) in Settings → Alerts, then send a test alert.', action: 'test-alert' }
    default:
      return { text: 'Re-check after fixing.' }
  }
}

function StepIcon({ step }: { step: SetupStep }) {
  if (step.ok) return <CheckCircle2 className="text-foreground size-5" aria-label="Done" />
  if (step.skipped) return <CircleDashed className="text-muted-foreground size-5" aria-label="Waiting on an earlier step" />
  return <Circle className="text-muted-foreground size-5" aria-label="Not done" />
}

function StepRow({ step, model, expanded, onToggle }: { step: SetupStep; model: string; expanded: boolean; onToggle: () => void }) {
  const fix = fixFor(step.id, model)
  const [token] = useApiToken()
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setBusy(true)
    setNote('')
    try {
      await fn()
      setNote(ok)
    } catch (e) {
      setNote(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
      void refreshSetup()
    }
  }
  return (
    <li className="py-3" data-testid={`setup-step-${step.id}`}>
      <div className="flex items-start gap-3">
        <StepIcon step={step} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-medium">{step.title}</span>
            {!step.ok && (
              <Badge variant={step.required ? 'default' : 'outline'} className="h-5 px-1.5 text-[10px]">
                {step.required ? 'Required' : 'Recommended'}
              </Badge>
            )}
          </div>
          <p className="text-muted-foreground text-xs">{step.message}</p>
        </div>
        {!step.ok && (
          <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={onToggle} aria-expanded={expanded}>
            How to fix <ChevronDown className={cn('size-3.5 transition-transform', expanded && 'rotate-180')} />
          </Button>
        )}
      </div>
      {!step.ok && expanded && (
        <div className="mt-3 ml-8 space-y-2 text-xs">
          <p>{fix.text}</p>
          {fix.commands?.map((c) => <Command key={c} cmd={c} />)}
          {fix.after && <p className="text-muted-foreground">{fix.after}</p>}
          {step.id === 'ai_model' && model && <Command cmd="make ai-check" />}
          <div className="flex flex-wrap items-center gap-2 pt-1">
            {fix.action === 'sync' && (
              <Button size="sm" variant="secondary" className="h-7 text-xs" disabled={busy || !tokenOf(token)}
                onClick={() => void run(() => syncMarketData(tokenOf(token)), 'Market data synced.')}>
                {busy ? <Loader2 className="animate-spin" /> : <RefreshCw />} Sync market data now
              </Button>
            )}
            {(fix.action === 'settings' || fix.action === 'test-alert') && (
              <Button size="sm" variant="secondary" className="h-7 text-xs" onClick={() => { closeSetup(); navigate(fix.action === 'test-alert' ? '/settings?tab=alerts' : '/settings') }}>
                Open Settings
              </Button>
            )}
            {fix.action === 'test-alert' && (
              <Button size="sm" variant="ghost" className="h-7 text-xs" disabled={busy || !tokenOf(token)}
                onClick={() => void run(() => sendTestAlert(tokenOf(token)), 'Test alert sent.')}>
                Send test alert
              </Button>
            )}
            <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => void refreshSetup()}>
              <RefreshCw /> Re-check
            </Button>
            {note && <span className="text-muted-foreground" role="status">{note}</span>}
          </div>
        </div>
      )}
    </li>
  )
}

let autoOpened = false

/** First-run setup wizard. Opens by itself while setup is incomplete (until
 * dismissed); reachable later from Settings and the command palette. */
export function SetupWizard() {
  const open = useSetupOpen()
  const status = useSetupStatus()
  const [model, setModel] = useState('')
  const [dontShow, setDontShow] = useState(setupDismissed)
  const [expanded, setExpanded] = useState<string | null>(null)

  useEffect(() => {
    if (autoOpened || status.kind !== 'ready') return
    autoOpened = true
    if (!status.data.all_ok && !setupDismissed()) openSetup()
  }, [status])

  useEffect(() => {
    if (!open) return
    const ctrl = new AbortController()
    getAIStatus(ctrl.signal).then((a) => setModel(a.model), () => undefined)
    return () => ctrl.abort()
  }, [open])

  const steps = status.kind === 'ready' ? status.data.steps : []
  const firstOpen = steps.find((s) => !s.ok && !s.skipped)?.id ?? null
  const shown = expanded === '' ? null : (expanded ?? firstOpen)
  const done = steps.filter((s) => s.ok).length
  const checking = status.kind === 'ready' && status.checking

  const onOpenChange = (o: boolean) => {
    if (o) openSetup()
    else {
      closeSetup()
      setExpanded(null)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Rocket className="size-4" /> Set up Gopher Capital
          </DialogTitle>
          <DialogDescription>
            {status.kind === 'ready'
              ? status.data.complete
                ? status.data.all_ok
                  ? 'Everything is ready. The simulation can run unattended.'
                  : 'Required steps are done. The recommended ones make the app more useful.'
                : 'A few things are needed before the simulation can run. Commands run in Terminal from the gopher-capital folder.'
              : 'Checking keys, market data, the local AI and alerts…'}
          </DialogDescription>
        </DialogHeader>

        {status.kind === 'loading' && (
          <div className="space-y-3" aria-busy>
            {Array.from({ length: 5 }, (_, i) => <Skeleton key={i} className="h-10 w-full" />)}
          </div>
        )}
        {status.kind === 'error' && (
          <div role="alert" className="rounded-md border p-4 text-sm">
            <p className="font-medium">Could not run the setup checks</p>
            <p className="text-muted-foreground mt-1 text-xs">{status.message}</p>
            <p className="mt-3 text-xs">Is the server running? Start it from the gopher-capital folder:</p>
            <div className="mt-2"><Command cmd="make dev" /></div>
          </div>
        )}
        {status.kind === 'ready' && (
          <>
            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-xs">
                <span className="font-medium tabular-nums">{done} of {steps.length} done</span>
                <span className="text-muted-foreground">Checked {ago(status.data.checked_at)}</span>
              </div>
              <Progress value={steps.length ? (done / steps.length) * 100 : 0} aria-label="Setup progress" />
            </div>
            <ul className="divide-y">
              {steps.map((s) => (
                <StepRow key={s.id} step={s} model={model} expanded={shown === s.id} onToggle={() => setExpanded(shown === s.id ? '' : s.id)} />
              ))}
            </ul>
          </>
        )}

        <DialogFooter className="items-center gap-3 sm:justify-between">
          <div className="flex items-center gap-2">
            <Checkbox id="setup-dont-show" checked={dontShow} onCheckedChange={(v) => {
              setDontShow(v === true)
              setSetupDismissed(v === true)
            }} />
            <Label htmlFor="setup-dont-show" className="text-muted-foreground text-xs font-normal">Don't open this automatically</Label>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => void refreshSetup()} disabled={checking || status.kind === 'loading'}>
              {checking ? <Loader2 className="animate-spin" /> : <RefreshCw />} Re-check all
            </Button>
            <Button size="sm" onClick={() => onOpenChange(false)}>
              {status.kind === 'ready' && status.data.all_ok ? 'Done' : 'Later'}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** Header button shown while required setup steps are missing. */
export function SetupLauncher() {
  const status = useSetupStatus()
  if (status.kind !== 'ready' || status.data.complete) return null
  const missing = status.data.steps.filter((s) => s.required && !s.ok).length
  return (
    <Button variant="outline" size="sm" className="h-8 gap-1.5 text-xs" onClick={openSetup} data-testid="setup-launcher" aria-label="Finish setup">
      <Rocket className="size-3.5" /> <span className="hidden 2xl:inline">Finish setup</span>
      <span className="bg-foreground text-background rounded-full px-1.5 text-[10px] font-semibold tabular-nums">{missing}</span>
    </Button>
  )
}

/** Settings card: summary plus a way back into the wizard. */
export function SetupCard() {
  const status = useSetupStatus()
  const summary =
    status.kind === 'ready'
      ? `${status.data.steps.filter((s) => s.ok).length} of ${status.data.steps.length} checks pass${status.data.complete ? '' : ' — required steps are missing'}.`
      : status.kind === 'error'
        ? 'Setup checks are unavailable.'
        : 'Checking…'
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3" data-testid="setup-card">
      <div className="flex items-center gap-3">
        <Rocket className="text-muted-foreground size-4" />
        <div>
          <p className="text-sm font-medium">First-run setup</p>
          <p className="text-muted-foreground text-xs">{summary}</p>
        </div>
      </div>
      <Button variant="outline" size="sm" onClick={() => { void refreshSetup(); openSetup() }}>Open setup checklist</Button>
    </div>
  )
}
