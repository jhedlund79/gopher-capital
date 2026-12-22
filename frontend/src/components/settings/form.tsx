import { Loader2, RotateCcw, Save } from 'lucide-react'
import { useCallback, useEffect, useState, type ReactNode } from 'react'

import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { useLiveEvent, useLivePublish } from '@/hooks/useLiveEvents'
import { rememberManualToken, type TokenState } from '@/lib/token'
import { getSettings } from '@/services/api'
import type { SettingsView } from '@/types/api'

/** What every settings form needs: the saved values, the token and where to put the result. */
export interface FormProps {
  view: SettingsView
  token: TokenState
  onSaved: (v: SettingsView) => void
}

/** The saved settings, reloaded when anything changes them elsewhere (header
 * risk switch, command palette, another tab). profileRev counts applied risk
 * profiles, for cards that load their own values. */
export function useSettingsView() {
  const [view, setView] = useState<SettingsView | null>(null)
  const [error, setError] = useState('')
  const [profileRev, setProfileRev] = useState(0)
  const publish = useLivePublish()
  useEffect(() => {
    getSettings().then(setView, (e: unknown) => setError(e instanceof Error ? e.message : String(e)))
  }, [])
  useLiveEvent(['settings.changed'], (ev) => {
    if (ev.data?.origin === 'settings-form') return
    getSettings().then(setView, () => undefined)
    if (ev.data?.profile) setProfileRev((x) => x + 1)
  })
  /** Tells the other cards on this page (e.g. the active risk preset) to refresh. */
  const announce = useCallback((sections: string[]) => publish({ type: 'settings.changed', data: { sections, origin: 'settings-form' } }), [publish])
  return { view, setView, error, profileRev, announce }
}

/** Save / reset footer shared by every section. */
export function Footer({ dirty, busy, overridden, onSave, onReset, error, saved, token }: {
  dirty: boolean
  busy: boolean
  overridden?: boolean
  onSave: () => void
  onReset?: () => void
  error: string
  saved: boolean
  token: string
}) {
  return (
    <CardFooter className="flex flex-wrap items-center gap-2 border-t pt-4">
      <Button size="sm" onClick={onSave} disabled={!dirty || busy || !token}>
        {busy ? <Loader2 className="animate-spin" /> : <Save />} Save
      </Button>
      {onReset && overridden && (
        <Button size="sm" variant="ghost" onClick={onReset} disabled={busy || !token}>
          <RotateCcw /> Reset to .env
        </Button>
      )}
      <span className="text-muted-foreground ml-auto text-xs">
        {error ? <span className="text-negative font-medium">{error}</span> : saved ? 'Saved. Applied immediately.' : dirty ? 'Unsaved changes' : overridden ? 'Changed from .env' : 'Using .env values'}
      </span>
    </CardFooter>
  )
}

export function useSaver(token: TokenState, onSaved: (v: SettingsView) => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const run = async (fn: () => Promise<SettingsView>) => {
    setBusy(true)
    setError('')
    setSaved(false)
    try {
      const v = await fn()
      rememberManualToken(token)
      onSaved(v)
      setSaved(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, saved, run, clear: () => setSaved(false) }
}

export function SectionCard({ title, desc, badge, children, footer }: { title: string; desc: ReactNode; badge?: ReactNode; children: ReactNode; footer?: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{desc}</CardDescription>
        {badge && <CardAction>{badge}</CardAction>}
      </CardHeader>
      <CardContent className="space-y-4">{children}</CardContent>
      {footer}
    </Card>
  )
}

/** Local form state that resets when the saved value really changes (compared by
 * content, so saving one form never wipes unsaved edits in another). Adjusted
 * during render rather than in an effect, so there is no extra render pass. */
export function useSynced<S, T>(source: S, init: (s: S) => T): [T, (v: T) => void] {
  const [state, setState] = useState(() => init(source))
  const [seen, setSeen] = useState(source)
  if (seen !== source && JSON.stringify(seen) !== JSON.stringify(source)) {
    setSeen(source)
    setState(init(source))
  }
  return [state, setState]
}

