import { ArrowRight, Check, ChevronDown, Loader2, Settings2, Shield, SlidersHorizontal } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import { fmtValue, profileIcons, riskLabels } from '@/components/RiskProfiles'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { Skeleton } from '@/components/ui/skeleton'
import { navigate } from '@/hooks/useHashRoute'
import { useLivePublish } from '@/hooks/useLiveEvents'
import { usePolling, type PollState } from '@/hooks/usePolling'
import { human, usd } from '@/lib/format'
import { onRiskProfileRequest, profileName } from '@/lib/profiles'
import { toast } from '@/lib/toast'
import { rememberManualToken, tokenOf, useApiToken } from '@/lib/token'
import { cn } from '@/lib/utils'
import { applyProfile, getProfiles } from '@/services/api'
import type { ProfilesView, RiskProfile } from '@/types/api'

const PROFILE_EVENTS = ['settings.changed'] as const

/** The risk presets and which one is active; reloads when settings change. */
export function useRiskProfiles(): PollState<ProfilesView> {
  return usePolling(loadProfiles, 60_000, PROFILE_EVENTS)
}

async function loadProfiles(signal: AbortSignal): Promise<ProfilesView> {
  const v = await getProfiles(signal)
  if (!Array.isArray(v?.profiles) || !v.match) throw new Error('Risk profiles unavailable')
  return v
}


/** Applies a profile with the dashboard token, then tells every view to refresh. */
export function useApplyRiskProfile(origin = 'switch') {
  const [token] = useApiToken()
  const publish = useLivePublish()
  const [busy, setBusy] = useState(false)
  const apply = async (p: RiskProfile): Promise<boolean> => {
    setBusy(true)
    try {
      await applyProfile(p.id, tokenOf(token))
      rememberManualToken(token)
      publish({ type: 'settings.changed', data: { sections: ['risk', 'strategy'], profile: p.id, origin } })
      toast({ kind: 'success', title: `Risk tolerance: ${p.name}`, body: 'New entries use these limits now. Open positions keep the stops they were opened with.' })
      return true
    } catch (e) {
      toast({ kind: 'error', title: `Could not apply ${p.name}`, body: e instanceof Error ? e.message : String(e) })
      return false
    } finally {
      setBusy(false)
    }
  }
  const tokenReady = !!tokenOf(token)
  const tokenHint = token.kind === 'loading' ? 'Checking the API token…' : 'Enter the API token in Settings to change risk tolerance.'
  return { apply, busy, tokenReady, tokenHint }
}

const changeLabel = (section: string, key: string) => (section === 'risk' ? (riskLabels[key] ?? human(key)) : human(key))

/** What a switch would change, with Apply / Cancel. */
export function ProfileConfirm({ profile, active, onCancel, onConfirm, busy, tokenReady, tokenHint }: {
  profile: RiskProfile
  active: string
  onCancel: () => void
  onConfirm: () => void
  busy: boolean
  tokenReady: boolean
  tokenHint: string
}) {
  const Icon = profileIcons[profile.id] ?? Shield
  const shown = profile.preview.slice(0, 5)
  const more = profile.preview.length - shown.length
  return (
    <div className="space-y-3" data-testid="risk-confirm">
      <div className="space-y-1">
        <p className="flex items-center gap-2 text-sm font-semibold">
          <Icon className="size-4" aria-hidden /> Switch to {profile.name}?
        </p>
        <p className="text-muted-foreground text-xs leading-relaxed">{profile.summary}</p>
      </div>
      {profile.preview.length === 0 && <dl className="bg-muted/40 grid grid-cols-2 gap-x-3 gap-y-1.5 rounded-md border px-3 py-2 text-xs">
        {([
          ['Positions', String(profile.risk.max_open_positions)],
          ['Invested at most', usd(profile.risk.max_exposure_cents)],
          ['Risk per trade', usd(profile.risk.risk_per_trade_max_cents)],
          ['Daily loss stop', usd(profile.risk.daily_loss_limit_cents)],
        ] as const).map(([k, v]) => (
          <div key={k}>
            <dt className="text-muted-foreground">{k}</dt>
            <dd className="font-medium tabular-nums">{v}</dd>
          </div>
        ))}
      </dl>}
      {profile.preview.length > 0 ? (
        <div className="space-y-1">
          <p className="text-muted-foreground text-[11px] font-medium tracking-wide uppercase">
            {profile.preview.length} value{profile.preview.length === 1 ? '' : 's'} change from {profileName(active)}
          </p>
          <ul className="divide-y text-xs">
            {shown.map((c) => (
              <li key={`${c.section}.${c.key}`} className="flex items-center gap-2 py-1">
                <span className="min-w-0 flex-1 truncate">{changeLabel(c.section, c.key)}</span>
                <span className="text-muted-foreground tabular-nums">{fmtValue(c, c.from)}</span>
                <ArrowRight className="text-muted-foreground size-3 shrink-0" aria-hidden />
                <span className="font-semibold tabular-nums">{fmtValue(c, c.to)}</span>
              </li>
            ))}
          </ul>
          {more > 0 && (
            <button type="button" className="text-muted-foreground hover:text-foreground text-xs underline underline-offset-4"
              onClick={() => (onCancel(), navigate('/settings'))}>
              +{more} more in Settings
            </button>
          )}
        </div>
      ) : (
        <p className="text-muted-foreground text-xs">Nothing changes: this preset is already in effect.</p>
      )}
      <p className="text-muted-foreground text-[11px] leading-relaxed">
        {tokenReady ? 'Takes effect immediately, no restart. Open positions keep their stops. Recorded in the activity log.' : tokenHint}
      </p>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
        <Button size="sm" onClick={onConfirm} disabled={busy || !tokenReady || !profile.available || profile.preview.length === 0} data-testid="risk-confirm-apply">
          {busy ? <Loader2 className="animate-spin" /> : <Check />} Apply {profile.name}
        </Button>
      </div>
    </div>
  )
}

/** Confirmation popover anchored to children, shared by the header and the Overview card. */
function ConfirmPopover({ view, pick, setPick, children, align = 'end' }: {
  view?: ProfilesView
  pick: string | null
  setPick: (id: string | null) => void
  children: ReactNode
  align?: 'start' | 'center' | 'end'
}) {
  const { apply, busy, tokenReady, tokenHint } = useApplyRiskProfile()
  const profile = view?.profiles.find((p) => p.id === pick)
  return (
    <Popover open={!!profile} onOpenChange={(o) => !o && !busy && setPick(null)}>
      <PopoverAnchor asChild>{children}</PopoverAnchor>
      <PopoverContent align={align} collisionPadding={12} className="max-h-(--radix-popover-content-available-height) w-80 overflow-y-auto"
        onOpenAutoFocus={(e) => e.preventDefault()}>
        {profile && view && (
          <ProfileConfirm profile={profile} active={view.match.profile} busy={busy} tokenReady={tokenReady} tokenHint={tokenHint}
            onCancel={() => setPick(null)} onConfirm={() => void apply(profile).then((ok) => ok && setPick(null))} />
        )}
      </PopoverContent>
    </Popover>
  )
}

/** Header dropdown: the active risk tolerance, switchable with a confirm step. */
export function RiskSwitch() {
  const res = useRiskProfiles()
  const view = res.kind === 'ready' ? res.data : undefined
  const [pick, setPick] = useState<string | null>(null)
  const choosing = useRef(false)
  useEffect(() => onRiskProfileRequest((id) => setPick(id)), [])
  if (res.kind === 'error') return null
  const active = view?.match.profile ?? ''
  const Icon = active === 'custom' ? SlidersHorizontal : (profileIcons[active] ?? Shield)
  return (
    <ConfirmPopover view={view} pick={pick} setPick={setPick}>
      <span className="inline-flex">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="outline" size="sm" className="h-8 gap-1.5 px-2 text-xs @4xl/hdr:px-2.5" disabled={!view}
              aria-label={`Risk tolerance: ${view ? profileName(active, view) : 'loading'}`} data-testid="risk-switch">
              <Icon className="size-3.5" />
              <span className="text-muted-foreground hidden @[68rem]/hdr:inline">Risk</span>
              <span className="hidden font-semibold @4xl/hdr:inline">{view ? profileName(active, view) : '…'}</span>
              <ChevronDown className="text-muted-foreground hidden size-3.5 @2xl/hdr:block" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-64"
            onCloseAutoFocus={(e) => {
              // Keep focus in the confirm popover that opens next.
              if (choosing.current) e.preventDefault()
              choosing.current = false
            }}>
            <DropdownMenuLabel className="text-muted-foreground text-xs font-medium">Risk tolerance</DropdownMenuLabel>
            {view?.profiles.map((p) => {
              const PIcon = profileIcons[p.id] ?? Shield
              const on = p.id === active
              return (
                <DropdownMenuItem key={p.id} disabled={!p.available || on} data-testid={`risk-option-${p.id}`}
                  onSelect={() => ((choosing.current = true), setPick(p.id))} className="items-start gap-2.5 py-2 data-[disabled]:opacity-100">
                  <PIcon className="mt-0.5" />
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-2 font-medium">{p.name}{on && <Badge className="h-4 px-1.5 text-[10px]">Active</Badge>}</span>
                    <span className="text-muted-foreground block text-xs leading-snug">
                      {p.risk.max_open_positions} position{p.risk.max_open_positions === 1 ? '' : 's'} · {usd(p.risk.max_exposure_cents)} max · {usd(p.risk.daily_loss_limit_cents)} daily stop
                    </span>
                  </span>
                </DropdownMenuItem>
              )
            })}
            <DropdownMenuItem disabled className="items-start gap-2.5 py-2 data-[disabled]:opacity-100" data-testid="risk-option-custom">
              <SlidersHorizontal className="mt-0.5" />
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2 font-medium">Custom{active === 'custom' && <Badge className="h-4 px-1.5 text-[10px]">Active</Badge>}</span>
                <span className="text-muted-foreground block text-xs leading-snug">Values edited by hand in Settings</span>
              </span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => navigate('/settings')}>
              <Settings2 /> Compare presets in Settings
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </span>
    </ConfirmPopover>
  )
}

/** Overview card: the three presets side by side, switchable in place. */
export function RiskToleranceCard() {
  const res = useRiskProfiles()
  const [pick, setPick] = useState<string | null>(null)
  if (res.kind === 'loading') return <Skeleton className="h-40 w-full" />
  if (res.kind === 'error') return null
  const view = res.data
  const active = view.match.profile
  return (
    <Card data-testid="risk-tolerance-card">
      <CardHeader>
        <CardTitle>Risk tolerance</CardTitle>
        <CardDescription>How much the simulation may invest and risk. Switching applies to the next entry, without a restart.</CardDescription>
        <CardAction>
          <Button variant="ghost" size="sm" className="text-muted-foreground h-7 text-xs" onClick={() => navigate('/settings')}>
            Details <ArrowRight />
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="@container space-y-3">
        {active === 'custom' && (
          <p className="text-muted-foreground flex items-center gap-2 text-xs">
            <SlidersHorizontal className="size-3.5" /> Custom values are active (edited in Settings). Choosing a preset replaces them.
          </p>
        )}
        <div className="grid gap-3 @2xl:grid-cols-3" role="radiogroup" aria-label="Risk tolerance">
          {view.profiles.map((p) => {
            const Icon = profileIcons[p.id] ?? Shield
            const on = p.id === active
            return (
              <ConfirmPopover key={p.id} view={view} pick={pick === p.id ? pick : null} setPick={setPick} align="start">
                <button type="button" role="radio" aria-checked={on} disabled={!p.available}
                  onClick={() => !on && setPick(p.id)}
                  className={cn('focus-visible:ring-ring @container/preset flex h-full min-w-0 flex-col gap-2.5 rounded-lg border p-4 text-left transition-colors outline-none focus-visible:ring-2',
                    on ? 'border-foreground bg-muted/50 ring-foreground ring-1' : 'hover:bg-muted/40',
                    !p.available && 'cursor-not-allowed opacity-50')}>
                  <span className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
                    <span className="flex min-w-0 items-center gap-2 text-sm font-semibold"><Icon className="size-4" aria-hidden /> {p.name}</span>
                    {on ? <Badge className="gap-1"><Check className="size-3" /> Active</Badge> : <span className="text-muted-foreground flex items-center gap-1 text-xs">Switch <ArrowRight className="size-3" /></span>}
                  </span>
                  <span className="text-muted-foreground line-clamp-3 text-xs leading-relaxed">{p.summary}</span>
                  <span className="grid grid-cols-2 gap-x-3 gap-y-2 border-t pt-2 text-[11px] leading-tight @[17rem]/preset:grid-cols-4 @[17rem]/preset:gap-x-2">
                    {([
                      ['Positions', String(p.risk.max_open_positions)],
                      ['Invested', usd(p.risk.max_exposure_cents)],
                      ['Per trade', usd(p.risk.risk_per_trade_max_cents)],
                      ['Daily stop', usd(p.risk.daily_loss_limit_cents)],
                    ] as const).map(([k, v]) => (
                      <span key={k} className="flex min-w-0 flex-col gap-0.5">
                        <span className="text-muted-foreground truncate">{k}</span>
                        <span className="truncate text-xs font-semibold tabular-nums">{v}</span>
                      </span>
                    ))}
                  </span>
                </button>
              </ConfirmPopover>
            )
          })}
        </div>
      </CardContent>
    </Card>
  )
}
