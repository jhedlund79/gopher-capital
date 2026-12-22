import { Download, Monitor, Moon, Rocket, Search, Shield, Sun } from 'lucide-react'
import { useEffect, useState } from 'react'

import { profileIcons } from '@/lib/riskProfiles'
import { useRiskProfiles } from '@/components/RiskSwitch'
import { Button } from '@/components/ui/button'
import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from '@/components/ui/command'
import { navigate } from '@/hooks/useHashRoute'
import { usePolling } from '@/hooks/usePolling'
import { requestRiskProfile } from '@/lib/profiles'
import { routeGroups, routes } from '@/lib/routes'
import { openSetup } from '@/lib/setup'
import { setTheme } from '@/lib/theme'
import { exportUrl, getMarketStatus } from '@/services/api'

/** Pages reachable with g + key, e.g. "g p" for Performance. */
export const goKeys: Record<string, string> = {
  o: '/', t: '/trading', p: '/performance', j: '/journal', r: '/reports', c: '/scanner', b: '/backtest', a: '/ai', l: '/activity', k: '/controls', i: '/longterm', m: '/real-money', s: '/settings',
}

const isTyping = (e: KeyboardEvent) => {
  const el = e.target as HTMLElement | null
  return !!el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))
}

/** ⌘K / Ctrl-K command palette plus "g x" navigation shortcuts. */
export function CommandPalette() {
  const [open, setOpen] = useState(false)
  const market = usePolling(getMarketStatus, 120_000)
  const symbols = market.kind === 'ready' ? market.data.symbols : []
  const profiles = useRiskProfiles()
  const pview = profiles.kind === 'ready' ? profiles.data : undefined

  useEffect(() => {
    let pendingG = 0
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen((o) => !o)
        return
      }
      if (isTyping(e) || e.metaKey || e.ctrlKey || e.altKey) return
      if (e.key === '/' ) {
        e.preventDefault()
        setOpen(true)
        return
      }
      if (e.key === 'g') {
        pendingG = Date.now()
        return
      }
      if (pendingG && Date.now() - pendingG < 1200 && goKeys[e.key]) {
        navigate(goKeys[e.key])
      }
      pendingG = 0
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const run = (fn: () => void) => {
    setOpen(false)
    fn()
  }
  const keyFor = (path: string) => Object.entries(goKeys).find(([, p]) => p === path)?.[0]

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="text-muted-foreground hidden h-8 w-40 justify-start gap-2 font-normal @4xl/hdr:flex @7xl/hdr:w-56"
        onClick={() => setOpen(true)}
        aria-label="Search and commands"
      >
        <Search className="size-4" />
        <span className="flex-1 text-left">Search…</span>
        <kbd className="bg-muted pointer-events-none rounded border px-1.5 font-mono text-[10px]">⌘K</kbd>
      </Button>
      <Button variant="ghost" size="icon" className="size-8 @4xl/hdr:hidden" onClick={() => setOpen(true)} aria-label="Search and commands">
        <Search className="size-4" />
      </Button>
      <CommandDialog open={open} onOpenChange={setOpen} title="Command palette" description="Go to a page, open a chart or run a command">
        <CommandInput placeholder="Type a page, symbol or command…" />
        <CommandList>
          <CommandEmpty>No results.</CommandEmpty>
          {routeGroups.map((g) => (
            <CommandGroup key={g} heading={g}>
              {routes
                .filter((r) => r.group === g)
                .map((r) => (
                  <CommandItem key={r.path} value={`${r.title} ${r.keywords ?? ''}`} onSelect={() => run(() => navigate(r.path))}>
                    <r.icon />
                    {r.title}
                    {keyFor(r.path) && <CommandShortcut>G {keyFor(r.path)?.toUpperCase()}</CommandShortcut>}
                  </CommandItem>
                ))}
            </CommandGroup>
          ))}
          {symbols.length > 0 && (
            <>
              <CommandSeparator />
              <CommandGroup heading="Symbols">
                {symbols.map((s) => (
                  <CommandItem key={s} value={`chart ${s}`} onSelect={() => run(() => navigate(`/scanner?symbol=${s}`))}>
                    <span className="font-mono font-medium">{s}</span>
                    <span className="text-muted-foreground">price chart and scan</span>
                  </CommandItem>
                ))}
              </CommandGroup>
            </>
          )}
          {pview && (
            <>
              <CommandSeparator />
              <CommandGroup heading="Risk tolerance">
                {pview.profiles.map((p) => {
                  const Icon = profileIcons[p.id] ?? Shield
                  const on = p.id === pview.match.profile
                  return (
                    <CommandItem key={p.id} value={`risk tolerance profile ${p.name} ${p.id}`} disabled={!p.available}
                      onSelect={() => run(() => !on && requestRiskProfile(p.id))}>
                      <Icon /> Risk: {p.name}
                      {on && <CommandShortcut>Active</CommandShortcut>}
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            </>
          )}
          <CommandSeparator />
          <CommandGroup heading="Commands">
            <CommandItem value="setup checklist first run wizard install keys ollama" onSelect={() => run(openSetup)}>
              <Rocket /> Open setup checklist
            </CommandItem>
            <CommandItem value="theme light" onSelect={() => run(() => setTheme('light'))}>
              <Sun /> Light theme
            </CommandItem>
            <CommandItem value="theme dark" onSelect={() => run(() => setTheme('dark'))}>
              <Moon /> Dark theme
            </CommandItem>
            <CommandItem value="theme system" onSelect={() => run(() => setTheme('system'))}>
              <Monitor /> Match system theme
            </CommandItem>
            {(['trades.csv', 'daily.csv', 'activity.csv'] as const).map((f) => (
              <CommandItem key={f} value={`export download ${f}`} onSelect={() => run(() => window.open(exportUrl(f), '_blank'))}>
                <Download /> Export {f}
              </CommandItem>
            ))}
          </CommandGroup>
        </CommandList>
      </CommandDialog>
    </>
  )
}
