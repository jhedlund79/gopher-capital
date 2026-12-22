import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { ModelLeaderboard } from '@/pages/AIModelsPage'
import { leaderboardFixture } from '@/test/leaderboard'

let fetchMock: ReturnType<typeof vi.fn>
beforeEach(() => {
  fetchMock = vi.fn((url: string) => {
    void url
    return Promise.resolve(new Response(JSON.stringify(leaderboardFixture()), { status: 200 }))
  })
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

const page = () => render(<TooltipProvider><ModelLeaderboard /></TooltipProvider>)

describe('ModelLeaderboard', () => {
  it('ranks models and shows the strategy baseline', async () => {
    page()
    await screen.findByText('Leaderboard')
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/ai/leaderboard?days=30')
    const rows = screen.getAllByRole('row').filter((r) => r.getAttribute('aria-selected') !== null)
    expect(rows).toHaveLength(3)
    expect(within(rows[0]).getByText('gemma3:12b')).toBeInTheDocument()
    expect(within(rows[0]).getByLabelText('Top model')).toBeInTheDocument()
    expect(within(rows[1]).getByText('is the gate')).toBeInTheDocument()
    expect(screen.getByText('44.4%')).toBeInTheDocument() // strategy alone
    expect(screen.getAllByText('invalid').length).toBeGreaterThan(0)
  })

  it('shows details for the selected model and changes the period', async () => {
    page()
    await screen.findByText('Leaderboard')
    fireEvent.click(screen.getByText('llama3.2:3b', { selector: 'td span' }))
    expect(screen.getByText('llama3.2:3b', { selector: '[data-slot=card-title]' })).toBeInTheDocument()
    expect(screen.getByText('missed winners').previousSibling).toHaveTextContent('2')
    fireEvent.click(screen.getByRole('radio', { name: '7d' }))
    await waitFor(() => expect(fetchMock.mock.calls.some((c) => c[0] === '/api/v1/ai/leaderboard?days=7')).toBe(true))
  })

  it('explains how to add shadow models when none are configured', async () => {
    fetchMock.mockImplementation(() =>
      Promise.resolve(new Response(JSON.stringify({ ...leaderboardFixture(), shadow_models: [] }), { status: 200 })))
    page()
    expect(await screen.findByText('No shadow models configured')).toBeInTheDocument()
  })
})
