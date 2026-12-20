import { Monitor, Moon, Sun } from 'lucide-react'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { setTheme, useTheme, type Theme } from '@/lib/theme'

const options: { value: Theme; label: string; icon: typeof Sun }[] = [
  { value: 'light', label: 'Light', icon: Sun },
  { value: 'dark', label: 'Dark', icon: Moon },
  { value: 'system', label: 'Match system', icon: Monitor },
]

/** Light / dark / system switch for the header. The choice is remembered. */
export function ThemeToggle() {
  const theme = useTheme()
  return (
    <ToggleGroup type="single" size="sm" variant="outline" value={theme} aria-label="Color theme"
      onValueChange={(v) => v && setTheme(v as Theme)}>
      {options.map(({ value, label, icon: Icon }) => (
        <Tooltip key={value}>
          <TooltipTrigger asChild>
            <ToggleGroupItem value={value} aria-label={`${label} theme`} className="text-muted-foreground data-[state=on]:bg-foreground/10 data-[state=on]:text-foreground px-2">
              <Icon className="size-4" />
            </ToggleGroupItem>
          </TooltipTrigger>
          <TooltipContent>{label}</TooltipContent>
        </Tooltip>
      ))}
    </ToggleGroup>
  )
}
