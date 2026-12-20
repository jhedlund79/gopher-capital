import { KeyRound, ShieldCheck } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import type { TokenState } from '@/lib/token'

/** Shows how state-changing requests are authorized. Normally nothing needs
 * typing: the local backend provides the token. A text box appears only when
 * that is not possible (e.g. the dashboard is opened from another machine). */
export function ApiTokenField({ state, onChange }: { state: TokenState; onChange: (token: string) => void }) {
  switch (state.kind) {
    case 'loading':
      return <Skeleton className="h-5 w-56" />
    case 'auto':
      return (
        <p className="text-muted-foreground flex items-center gap-2 text-sm" data-testid="token-auto">
          <ShieldCheck className="size-4" aria-hidden /> Authorized automatically on this computer
        </p>
      )
    case 'missing':
      return (
        <Alert>
          <KeyRound />
          <AlertTitle>API_TOKEN is not set</AlertTitle>
          <AlertDescription>
            Controls are locked until <code className="font-mono">API_TOKEN</code> is set in <code className="font-mono">.env</code>. Run{' '}
            <code className="font-mono">make setup</code> (it creates one), then restart the backend.
          </AlertDescription>
        </Alert>
      )
    case 'manual':
      return (
        <div className="space-y-2">
          <Label htmlFor="api-token" className="flex items-center gap-2">
            <KeyRound className="size-4" /> API token
          </Label>
          <Input id="api-token" type="password" autoComplete="off" placeholder="API_TOKEN from .env" value={state.token}
            onChange={(e) => onChange(e.target.value)} className="max-w-sm font-mono" />
          <p className="text-muted-foreground text-xs">Automatic sign-in isn't available here ({state.reason}). Paste the API_TOKEN value from your .env.</p>
        </div>
      )
  }
}
