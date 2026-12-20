import { Activity, Gauge } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'

import { AlertsBell } from '@/components/AlertsBell'
import { CommandPalette } from '@/components/CommandPalette'
import { LiveIndicator } from '@/components/LiveIndicator'
import { ModeBadge } from '@/components/ModeBadge'
import { AutopilotChip } from '@/pages/AutopilotPage'
import { RegimeChip } from '@/components/RegimeCard'
import { ServerGate } from '@/components/ServerStatus'
import { ThemeToggle } from '@/components/ThemeToggle'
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
import { getMarketStatus, getSimulation } from '@/services/api'

const MARKET_EVENTS = ['market.sync', 'session'] as const

const clockFmt = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hour: 'numeric', minute: '2-digit', second: '2-digit' })

function Clock() {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 1000)
    return () => clearInterval(id)
  }, [])
  return <span className="font-mono text-xs tabular-nums">{clockFmt.format(now)} ET</span>
}

function MarketBadge() {
  const m = usePolling(getMarketStatus, 30_000, MARKET_EVENTS)
  if (m.kind !== 'ready') return null
  const mk = m.data.market
  const label = !mk.calendar_known ? 'Calendar unknown' : mk.is_open ? 'Market open' : 'Market closed'
  const hint = mk.is_open ? `Closes ${exchangeTime(mk.next_close)}` : mk.next_open ? `Opens ${exchangeTime(mk.next_open)}` : ''
  return (
    <span className="hidden items-center gap-2 sm:flex" title={hint}>
      <span className={`size-2 rounded-full ${mk.is_open ? 'bg-foreground' : 'border-muted-foreground border'}`} aria-hidden />
      <span className="text-xs font-medium">{label}</span>
      <span className="text-muted-foreground hidden text-xs 2xl:inline">{hint}</span>
    </span>
  )
}

function SessionBadge() {
  const s = usePolling(getSimulation, 15_000)
  if (s.kind !== 'ready') return null
  const st = s.data.session?.status ?? 'no session'
  return (
    <Badge variant={st === 'running' ? 'default' : 'outline'} className="capitalize">
      <Activity /> {st}
    </Badge>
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
                    <Gauge className="size-4" />
                  </div>
                  <div className="grid flex-1 text-left text-sm leading-tight">
                    <span className="truncate font-semibold">MicroTrader AI</span>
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
      <SidebarInset>
        <header className="bg-background/95 sticky top-0 z-10 flex h-14 shrink-0 items-center gap-3 border-b px-4 backdrop-blur">
          <SidebarTrigger className="-ml-1" />
          <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
          <div className="flex min-w-0 flex-1 items-center gap-3">
            <h1 className="shrink-0 text-sm font-semibold whitespace-nowrap">{current.title}</h1>
            <ModeBadge />
          </div>
          <CommandPalette />
          <LiveIndicator />
          <MarketBadge />
          <RegimeChip />
          <Separator orientation="vertical" className="hidden data-[orientation=vertical]:h-4 sm:block" />
          <span className="hidden xl:inline">
            <Clock />
          </span>
          <SessionBadge />
          <SetupLauncher />
          <AlertsBell />
          <ThemeToggle />
        </header>
        <div className="mx-auto w-full max-w-7xl flex-1 space-y-1 p-4 md:p-6">
          <p className="text-muted-foreground mb-5 text-sm">{current.description}</p>
          <ServerGate>{children}</ServerGate>
        </div>
      </SidebarInset>
      <SetupWizard />
    </SidebarProvider>
  )
}
