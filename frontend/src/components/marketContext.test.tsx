import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { resetTokenCache } from '@/lib/token'
import { marketContext, newsList, symbolNews } from '@/test/marketContextFixtures'
import type { MarketContext } from '@/types/marketContext'

import { MarketFiltersCard } from './MarketFiltersCard'
import { HeadlineList, NewsPanel, SymbolNewsCard } from './NewsPanel'
import { RegimeCard } from './RegimeCard'

function serve(routes: Record<string, unknown>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (init?.method === 'PUT') {
      const b = JSON.parse(init.body as string)
      return new Response(JSON.stringify({ ...marketContext, regime_config: b.regime, news_config: b.news }), { status: 200 })
    }
    for (const [k, v] of Object.entries(routes)) if (url.includes(k)) return new Response(JSON.stringify(v), { status: 200 })
    return new Response('{"error":"not found"}', { status: 404 })
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

afterEach(() => {
  vi.unstubAllGlobals()
  resetTokenCache()
})

describe('RegimeCard', () => {
  it('shows the level, effect, readings and the explanation', async () => {
    serve({ '/market-context': marketContext })
    render(<RegimeCard />)
    expect(await screen.findByText('new entries at full size', { exact: false })).toBeInTheDocument()
    expect(screen.getAllByTestId('regime-badge')[0]).toHaveTextContent('Neutral')
    expect(screen.getByText('598.42')).toBeInTheDocument()
    expect(screen.getByText('−0.93%')).toBeInTheDocument()
    expect(screen.getByText('caution: drawdown past 0.75%')).toBeInTheDocument()
    expect(screen.getByText(/Exits are never affected/)).toBeInTheDocument()
  })

  it('says when the filter is off and blocks on risk-off', async () => {
    const off: MarketContext = { ...marketContext, regime: { ...marketContext.regime, enabled: false } }
    serve({ '/market-context': off })
    const { unmount } = render(<RegimeCard />)
    expect(await screen.findByText('Filter off')).toBeInTheDocument()
    unmount()
    const blocked: MarketContext = { ...marketContext, regime: { ...marketContext.regime, level: 'risk_off', effect: 'new entries blocked', blocks_entries: true } }
    serve({ '/market-context': blocked })
    render(<RegimeCard />)
    expect((await screen.findAllByText(/new entries blocked/)).length).toBeGreaterThan(0)
    expect(screen.getAllByTestId('regime-badge')[0]).toHaveTextContent('Risk-off')
  })
})

describe('news', () => {
  it('flags earnings and major news, and lists the selected symbol', async () => {
    serve({ '/news': newsList })
    render(<NewsPanel />)
    expect(await screen.findByText('Earnings today')).toBeInTheDocument()
    expect(screen.getByText('Earnings soon')).toBeInTheDocument()
    expect(screen.getByText('Major news')).toBeInTheDocument()
    // First flagged symbol is selected by default.
    expect(screen.getByText('NVIDIA Shares Rise Premarket After Record Data Center Sales')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /^MSFT/ }))
    expect(screen.getByText('Microsoft Announces New Data Center Investment In Ohio')).toBeInTheDocument()
    expect(screen.getByText(/Alpaca offers no earnings calendar/)).toBeInTheDocument()
  })

  it('links only https URLs', () => {
    render(<HeadlineList articles={[...symbolNews[0].articles, { ...symbolNews[0].articles[0], id: 1, headline: 'Bad link', url: 'javascript:alert(1)' }]} />)
    expect(screen.getByText('NVIDIA Shares Rise Premarket After Record Data Center Sales').closest('a')).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getByText('Bad link').closest('a')).toBeNull()
    expect(screen.getByText('NVIDIA Q4 Earnings Preview: What To Expect After The Bell').closest('a')).toBeNull()
  })

  it('shows one symbol for the journal', async () => {
    serve({ '/news/AAPL': symbolNews[1] })
    render(<SymbolNewsCard symbol="AAPL" />)
    expect(await screen.findByText('Apple Downgraded At Example Securities On China Demand')).toBeInTheDocument()
    expect(screen.getByText('Major news')).toBeInTheDocument()
  })
})

describe('MarketFiltersCard', () => {
  it('saves changed settings with the token', async () => {
    const f = serve({ '/market-context': marketContext })
    render(<MarketFiltersCard token={{ kind: 'auto', token: 'tok' }} />)
    const save = await screen.findByRole('button', { name: /Save/ })
    expect(save).toBeDisabled()
    fireEvent.click(screen.getByRole('radio', { name: 'Shrink size' }))
    fireEvent.click(screen.getByLabelText('Skip new entries on earnings day'))
    expect(save).toBeEnabled()
    fireEvent.click(save)
    await waitFor(() => expect(screen.getByText(/Saved/)).toBeInTheDocument())
    const put = f.mock.calls.find(([, init]) => init?.method === 'PUT')!
    expect((put[1]!.headers as Record<string, string>).Authorization).toBe('Bearer tok')
    const body = JSON.parse(put[1]!.body as string)
    expect(body.regime.risk_off_action).toBe('shrink')
    expect(body.news.skip_earnings_day).toBe(false)
  })
})
