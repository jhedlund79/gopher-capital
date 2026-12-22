import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { MonthlyReports } from '@/components/MonthlyReports'
import { resetTokenCache } from '@/lib/token'

afterEach(() => vi.unstubAllGlobals())

it.each([
  [['ntfy', 'desktop'], [], 'Sent to your phone.'],
  [['desktop'], [], /Phone alerts are not set up/],
  [['desktop'], ['ntfy'], /did not accept it/],
])('says honestly whether the report reached the phone (%s, failed %s)', async (channels, failed, text) => {
  resetTokenCache()
  const report = { month: '2026-12', complete: false, real_money: false, generated_at: '', title: 'December 2026 so far', text: 'Trading run: +$1.00' }
  vi.stubGlobal('fetch', vi.fn((url: string) => Promise.resolve(new Response(JSON.stringify(
    url.includes('/auth/local-token') ? { token: 'tok', configured: true } : url.endsWith('/send') ? { report, channels, failed } : { reports: [] }), { status: 200 }))))
  render(<MonthlyReports />)
  const b = await screen.findByRole('button', { name: /Send this month so far/ })
  await waitFor(() => expect(b).toBeEnabled())
  fireEvent.click(b)
  expect(await screen.findByText(text)).toBeInTheDocument()
  expect(screen.getByText(/Trading run/)).toBeInTheDocument()
})
