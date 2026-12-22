import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { Calibration, OpsView } from '@/types/safeguards'
import { CalibrationPanel, OpsCard } from './OpsCard'

const ops: OpsView = {
  healthy: false,
  problems: ['disk: 900 MB free (below 2048 MB)'],
  checks: [
    { name: 'disk', ok: false, critical: true, detail: '900 MB free (below 2048 MB)' },
    { name: 'sleep', ok: true, critical: false, detail: 'kept awake by caffeinate (launchd agent)' },
  ],
  heartbeat: { enabled: true, last_ok: true, healthy: false, summary: 'reporting problems', interval_seconds: 60, fail_url_set: true },
  remote_kill: { enabled: false, connected: false },
  power: { system_sleep_minutes: 0, autorestart: true, known: true },
  caffeinate: true,
}

const side = { n: 40, mean_bps: 3, median_bps: 2.5, p75_bps: 7.2, p90_bps: 11, worst_bps: 20, spread_bps: 4 }
const cal: Calibration = {
  generated_at: '2026-12-18T15:00:00Z', since: '2026-09-19T15:00:00Z', configured_bps: 5, buy: side, sell: side, all: side,
  recommended_bps: 8, status: 'optimistic', min_samples: 30, message: 'Real paper fills are worse than the simulator assumes.',
  auto: true, effective_bps: 8,
}

afterEach(() => vi.unstubAllGlobals())

describe('OpsCard', () => {
  it('shows health problems, the self-check and fill calibration', async () => {
    vi.stubGlobal('fetch', vi.fn((url: string) =>
      Promise.resolve(new Response(JSON.stringify(url.endsWith('/calibration') ? cal : ops), { status: 200 }))))
    render(<><OpsCard /><CalibrationPanel /></>)
    expect(await screen.findByTestId('ops-health')).toHaveTextContent('Unhealthy')
    expect(screen.getByText('Disk space')).toBeInTheDocument()
    expect(screen.getByText(/REMOTE_KILL_TOPIC/)).toBeInTheDocument()
    await waitFor(() => expect(screen.getByTestId('calibration')).toHaveTextContent('Too optimistic'))
    expect(screen.getByTestId('calibration')).toHaveTextContent('8.0 bps')
  })
})
