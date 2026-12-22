import { Activity } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { AlertsBell } from '@/components/AlertsBell'
import { AppLogo } from '@/components/AppLogo'
import { CommandPalette } from '@/components/CommandPalette'
import { LiveIndicator } from '@/components/LiveIndicator'
import { ModeBadge } from '@/components/ModeBadge'
import { AutopilotChip } from '@/pages/AutopilotPage'
import { RegimeChip } from '@/components/RegimeCard'
import { ServerGate } from '@/components/ServerStatus'
import { RiskSwitch } from '@/components/RiskSwitch'
import { ThemeToggle } from '@/components/ThemeToggle'
import { Toaster } from '@/components/Toaster'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Badge } from '@/components/ui/badge'
import { SetupLauncher, SetupWizard } from '@/features/setup/SetupWizard'
import { Separator } from '@/components/ui/separator'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar'
import { usePolling } from '@/hooks/usePolling'
import { exchangeTime } from '@/lib/format'
import { routeGroups, routes } from '@/lib/routes'
import { cn } from '@/lib/utils'
import { getMarketStatus, getSimulation } from '@/services/api'

const MARKET_EVENTS = ['market.sync', 'session'] as const

const clockFmt = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hour: 'numeric', minute: '2-digit', second: '2-digit' })

function Clock() {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 1000)
    return () => clearInterval(id)
  }, [])
  return <span className="text-muted-foreground font-mono text-xs tabular-nums">{clockFmt.format(now)} ET</span>
}

function useMarket() {
  const m = usePolling(getMarketStatus, 30_000, MARKET_EVENTS)
  if (m.kind !== 'ready') return null
  const mk = m.data.market
  return {
    open: mk.is_open,
    label: !mk.calendar_known ? 'Calendar unknown' : mk.is_open ? 'Market open' : 'Market closed',
    short: !mk.calendar_known ? 'Unknown' : mk.is_open ? 'Open' : 'Closed',
    hint: mk.is_open ? `Closes ${exchangeTime(mk.next_close)}` : mk.next_open ? `Opens ${exchangeTime(mk.next_open)}` : '',
  }
}

const MarketDot = ({ open }: { open: boolean }) => (
  <span className={cn('size-2 shrink-0 rounded-full', open ? 'bg-foreground' : 'border-muted-foreground border')} aria-hidden />
)

function MarketBadge() {
  const mk = useMarket()
  if (!mk) return null
  return (
    <span className="flex items-center gap-1.5 whitespace-nowrap" title={mk.hint} data-testid="market-badge">
      <MarketDot open={mk.open} />
      <span className="hidden text-xs font-medium @[68rem]/hdr:inline">{mk.label}</span>
      <span className="text-xs font-medium @[68rem]/hdr:hidden">{mk.short}</span>
    </span>
  )
}

function useSessionStatus() {
  const s = usePolling(getSimulation, 15_000)
  return s.kind === 'ready' ? (s.data.session?.status ?? 'no session') : null
}

function SessionBadge() {
  const st = useSessionStatus()
  if (!st) return null
  return (
    <Badge variant={st === 'running' ? 'default' : 'outline'} className="capitalize" title="Simulation session">
      <Activity /> {st}
    </Badge>
  )
}

const Divider = () => <span className="bg-border h-4 w-px shrink-0" aria-hidden />

/** Secondary status (live stream, market, regime, clock, session) in one
 * compact group; it collapses into a popover on small screens. */
function StatusCluster() {
  return (
    <>
      <div className="bg-muted/30 hidden h-8 shrink-0 items-center gap-2.5 rounded-md border px-2.5 @2xl/hdr:flex" role="group" aria-label="Status">
        <LiveIndicator />
        <Divider />
        <MarketBadge />
        <span className="hidden items-center gap-2.5 @4xl/hdr:flex">
          <Divider />
          <RegimeChip always />
        </span>
        <span className="hidden items-center gap-2.5 @7xl/hdr:flex">
          <Divider />
          <Clock />
        </span>
        <Divider />
        <SessionBadge />
      </div>
      <MobileStatus />
    </>
  )
}

function MobileStatus() {
  const mk = useMarket()
  const st = useSessionStatus()
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon" className="relative size-8 @2xl/hdr:hidden" aria-label="Status">
          <Activity className="size-4" />
          {mk && <span className={cn('absolute top-1.5 right-1.5 size-1.5 rounded-full', mk.open ? 'bg-foreground' : 'border-muted-foreground border')} />}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 p-3">
        <dl className="space-y-2.5 text-xs">
          <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">Updates</dt><dd><LiveIndicator /></dd></div>
          <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">Market</dt>
            <dd className="text-right font-medium">{mk ? <>{mk.label}<span className="text-muted-foreground block font-normal">{mk.hint}</span></> : '…'}</dd></div>
          <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">Regime</dt><dd><RegimeChip always /></dd></div>
          <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">Session</dt><dd className="font-medium capitalize">{st ?? '…'}</dd></div>
          <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">Time</dt><dd><Clock /></dd></div>
        </dl>
      </PopoverContent>
    </Popover>
  )
}

export function AppShell({ route, children }: { route: string; children: ReactNode }) {
  const current = routes.find((r) => r.path === route) ?? routes[0]
  return (
    <SidebarProvider>
      <Sidebar collapsible="icon" variant="inset">
        <SidebarHeader>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton size="lg" asChild>
                <a href="#/">
                  <div className="bg-sidebar-primary text-sidebar-primary-foreground flex aspect-square size-8 items-center justify-center rounded-lg">
                    <AppLogo className="size-5" />
                  </div>
                  <div className="grid flex-1 text-left text-sm leading-tight">
                    <span className="truncate font-semibold">Gopher Capital</span>
                    <span className="text-muted-foreground truncate text-xs">Autonomous simulation</span>
                  </div>
                </a>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>
        <SidebarContent>
          {routeGroups.map((g) => (
            <SidebarGroup key={g}>
              <SidebarGroupLabel>{g}</SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {routes
                    .filter((r) => r.group === g)
                    .map((r) => (
                      <SidebarMenuItem key={r.path}>
                        <SidebarMenuButton asChild isActive={r.path === current.path} tooltip={r.title}>
                          <a href={`#${r.path}`}>
                            <r.icon />
                            <span>{r.title}</span>
                          </a>
                        </SidebarMenuButton>
                        {r.path === '/autopilot' && <AutopilotChip />}
                      </SidebarMenuItem>
                    ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ))}
        </SidebarContent>
        <SidebarFooter>
          <div className="text-muted-foreground px-2 py-1 text-[11px] leading-snug group-data-[collapsible=icon]:hidden">
            Simulation only. No real money, no live orders.
          </div>
        </SidebarFooter>
      </Sidebar>
      <SidebarInset className="min-w-0">
        <header className="@container/hdr bg-background/95 supports-[backdrop-filter]:bg-background/80 sticky top-0 z-10 flex h-14 shrink-0 items-center gap-2 border-b px-3 backdrop-blur md:px-4">
          <SidebarTrigger className="-ml-1 shrink-0" />
          <Separator orientation="vertical" className="mr-1 hidden data-[orientation=vertical]:h-4 md:block" />
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <h1 className="sr-only min-w-0 truncate text-sm font-semibold md:not-sr-only">{current.title}</h1>
            <ModeBadge />
          </div>
          <div className="flex shrink-0 items-center gap-1 md:gap-2">
            <CommandPalette />
            <StatusCluster />
            <RiskSwitch />
            <SetupLauncher />
            <AlertsBell />
            <ThemeToggle />
          </div>
        </header>
        <div className="mx-auto w-full max-w-7xl flex-1 space-y-1 p-4 md:p-6">
          <p className="mb-0.5 text-lg font-semibold tracking-tight md:hidden" aria-hidden>{current.title}</p>
          <p className="text-muted-foreground mb-5 text-sm">{current.description}</p>
          <ServerGate>{children}</ServerGate>
        </div>
      </SidebarInset>
      <SetupWizard />
      <Toaster />
    </SidebarProvider>
  )
}
