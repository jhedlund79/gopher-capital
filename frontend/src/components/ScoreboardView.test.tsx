import '@testing-library/jest-dom/vitest'
import { render, screen, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { ScoreboardView } from '@/components/ScoreboardView'
import { scoreboard } from '@/test/scoreboard'
import type { Scoreboard } from '@/types/scoreboard'

const show = (b: Scoreboard) => {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(JSON.stringify(b), { status: 200 }))))
  render(<ScoreboardView />)
}
afterEach(() => vi.unstubAllGlobals())

it('shows each run next to the S&P 500 with what luck explains', async () => {
  show(scoreboard)
  expect(await screen.findByText(/30 days is too short to prove/)).toBeInTheDocument()
  const arkk = screen.getByTestId('score-portfolio-2')
  expect(arkk).toHaveTextContent('+4.1%+1.2%+2.9 pts')
  expect(arkk).toHaveTextContent('Could be luckWithout any skill, 21% chance of doing this well')
  const trading = screen.getByTestId('score-sim_1')
  expect(trading).toHaveTextContent('−0.6% without data cost')
  expect(trading).toHaveTextContent('under 1% chance of doing this badly')
  expect(within(trading).getByRole('link')).toHaveAttribute('href', '#/performance?tab=run')
  expect(screen.getByTestId('score-daily')).toHaveTextContent('Too early')
  expect(within(screen.getByTestId('score-daily')).queryByRole('img')).toBeNull()
  expect(screen.getByText(/1 trading run stopped within a few days/)).toBeInTheDocument()
})

it('says what to do when nothing was tested yet', async () => {
  const none = { headline: 'No results yet.', rows: [] }
  show({ ...scoreboard, runs: none, tests: none })
  expect(await screen.findByText('No run has a closing value yet.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Daily strategy' })).toHaveAttribute('href', '#/daily?tab=backtest')
})
