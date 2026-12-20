import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { usePolling } from '@/hooks/usePolling'
import { getSessions } from '@/services/api'

const fmt = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'America/New_York' })

/** Chooses which simulation session a page reports on ("" = current). */
export function SessionPicker({ value, onChange }: { value: string; onChange: (id: string) => void }) {
  const s = usePolling(getSessions, 60_000)
  const sessions = s.kind === 'ready' ? s.data.sessions : []
  if (sessions.length < 2) return null
  return (
    <Select value={value || 'current'} onValueChange={(v) => onChange(v === 'current' ? '' : v)}>
      <SelectTrigger className="w-64" aria-label="Simulation session">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="current">Current session</SelectItem>
        {sessions.map((x) => (
          <SelectItem key={x.id} value={x.id}>
            {x.name || 'Simulation'} · {fmt.format(new Date(x.started_at))} · {x.status}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
