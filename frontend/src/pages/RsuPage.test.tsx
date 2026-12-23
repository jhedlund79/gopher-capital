import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { resetTokenCache } from '@/lib/token'
import { RsuPage } from '@/pages/RsuPage'
import type { RsuPlan, RsuView } from '@/types/rsu'

const view: RsuView = {
  settings: { symbol: 'AXP', other_savings_cents: 5_000_000 }, quote: { price: 310, date: '2026-12-18' }, today: '2026-12-21',
  lots: [{ id: 3, date: '2026-02-02', grant: 'G1', shares: 20, withheld: 7, withheld_known: true, price: 320, source: 'manual', upcoming: false, sold: 0, held: 13, income_cents: 640_000, basis_cents: 416_000,
    value_cents: 403_000, gain_cents: -13_000, long_term_on: '2027-02-03', long_term: false, days_to_long_term: 44, needs_price: false, sales: [] }],
  totals: { held: 13, value_cents: 403_000, basis_cents: 416_000, long_term_held: 0, long_term_gain_cents: 0, short_term_held: 13, short_term_gain_cents: -13_000,
    missing_price: 0, missing_withheld: 0, upcoming_shares: 0, upcoming_value_cents: 0, share_of_savings: 0.0746 },
}
const plan: RsuPlan = { kind: 'vests', adds: 1, updates: 0, same: 0, skips: 1, applied: false, changes: [
  { line: 2, action: 'add', vest: { id: 0, date: '2025-02-03', grant: 'G1', shares: 20, withheld: 7, withheld_known: true, price: 250.5, source: 'import' } },
  { line: 3, action: 'skip', reason: 'a different stock' },
] }

let calls: { url: string; init?: RequestInit }[]
let fail: string
beforeEach(() => {
  calls = []
  fail = ''
  resetTokenCache()
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    calls.push({ url, init })
    if (fail && init?.method && init.method !== 'GET') return Promise.resolve(new Response(JSON.stringify({ error: fail }), { status: 400 }))
    const body = url.includes('/auth/local-token') ? { token: 'tok', configured: true } : url.endsWith('/rsu/import') ? plan : view
    return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }))
  }))
})
afterEach(() => vi.unstubAllGlobals())
const renderPage = () => render(<TooltipProvider><RsuPage /></TooltipProvider>)
const sent = (path: string) => calls.filter((c) => c.url.endsWith(path) && c.init?.method).map((c) => JSON.parse(String(c.init?.body)) as Record<string, unknown>)

it('shows basis, holding period and the share of savings', async () => {
  renderPage()
  const lots = await screen.findByTestId('rsu-lots')
  expect(lots).toHaveTextContent('$4,160.00')
  expect(lots).toHaveTextContent('Long-term from Feb 3, 2027')
  expect(lots).toHaveTextContent('44 days to go')
  expect(screen.getByTestId('rsu-savings')).toHaveTextContent('7.5%')
  expect(screen.getByText('For orientation, not tax advice')).toBeInTheDocument()
})

it('previews an import and saves only after confirming', async () => {
  renderPage()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Choose file' })).toBeEnabled())
  fireEvent.change(screen.getByLabelText('File to import'), { target: { files: [new File(['a,b'], 'Releases Report.csv')] } })
  const go = await screen.findByRole('button', { name: 'Import 1 line' })
  expect(screen.getByTestId('rsu-import')).toHaveTextContent('Skipped: a different stock')
  expect(sent('/rsu/import')).toEqual([{ content: btoa('a,b'), apply: false }])
  fireEvent.click(go)
  expect(await screen.findByText('Imported: 1 new, 0 updated.')).toBeInTheDocument()
  expect(sent('/rsu/import')[1]).toEqual({ content: btoa('a,b'), apply: true })
})

it('keeps an open form when a refresh fails', async () => {
  const { useKept } = await import('@/hooks/useKept')
  const { renderHook } = await import('@testing-library/react')
  const h = renderHook(({ st }) => useKept(st), { initialProps: { st: { kind: 'loading' } as Parameters<typeof useKept<number>>[0] } })
  expect(h.result.current).toEqual({ data: null, error: '' })
  h.rerender({ st: { kind: 'ready', data: 7 } })
  h.rerender({ st: { kind: 'error', message: 'down' } })
  expect(h.result.current).toEqual({ data: 7, error: 'down' })
  const o = renderHook(({ st }) => useKept(st), { initialProps: { st: { kind: 'ready', data: { a: 1 } } as Parameters<typeof useKept<{ a: number }>>[0] } })
  const first = o.result.current.data
  o.rerender({ st: { kind: 'ready', data: { a: 1 } } })
  expect(o.result.current.data).toBe(first)
  o.rerender({ st: { kind: 'ready', data: { a: 2 } } })
  expect(o.result.current.data).toEqual({ a: 2 })
})

it('adds a vest by hand and keeps the form open when it is refused', async () => {
  renderPage()
  const add = await screen.findByRole('button', { name: 'Add vest' })
  await waitFor(() => expect(add).toBeEnabled())
  fireEvent.click(add)
  const d = within(await screen.findByRole('dialog'))
  fireEvent.click(d.getByRole('button', { name: 'Add vest' }))
  expect(await d.findByRole('alert')).toHaveTextContent('Enter the vest date.')
  fireEvent.change(d.getByLabelText('Vest date'), { target: { value: '2026-08-03' } })
  fireEvent.change(d.getByLabelText('Shares vested'), { target: { value: '1,200' } })
  fireEvent.change(d.getByLabelText('Market price at vest ($)'), { target: { value: '305,25' } })
  fireEvent.click(d.getByRole('button', { name: 'Add vest' }))
  expect(await d.findByText('Shares withheld and price must be numbers.')).toBeInTheDocument()
  fireEvent.change(d.getByLabelText('Market price at vest ($)'), { target: { value: '$305.25' } })
  fail = 'that vest is already entered'
  fireEvent.click(d.getByRole('button', { name: 'Add vest' }))
  expect(await d.findByText('that vest is already entered')).toBeInTheDocument()
  fail = ''
  fireEvent.click(d.getByRole('button', { name: 'Add vest' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(sent('/rsu/vests').at(-1)).toEqual({ date: '2026-08-03', grant: '', shares: 1200, withheld: null, price: 305.25 })
})

it('offers to sign in where the token is not provided', async () => {
  let ok = false
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
    if (url.includes('/auth/local-token')) return Promise.resolve(new Response(JSON.stringify({ error: 'not local' }), { status: 403 }))
    if (url.endsWith('/auth/session')) ok = new Headers(init?.headers).get('Authorization') === 'Bearer secret'
    return Promise.resolve(new Response(JSON.stringify(ok ? view : { error: 'sign in' }), { status: ok ? 200 : 401 }))
  }))
  renderPage()
  fireEvent.change(await screen.findByLabelText('API token'), { target: { value: 'secret' } })
  fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByTestId('rsu-lots')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add vest' })).toBeEnabled())
})
