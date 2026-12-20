// Fixtures for the market regime and news endpoints.
import { marketContext, newsList, symbolNews } from '../src/test/marketContextFixtures'

export function marketContextFixture(p: string): unknown {
  if (p === '/market-context') return marketContext
  if (p === '/news') return newsList
  const m = /^\/news\/([A-Z.]+)$/.exec(p)
  if (m) {
    return symbolNews.find((s) => s.symbol === m[1]) ?? {
      symbol: m[1], fetched_at: '2026-12-21T16:55:00Z', flags: { earnings_today: false, earnings_soon: false, major_news: false, count_24h: 0, reasons: [] },
      articles: [{ id: 1, headline: `${m[1]} Shares Edge Higher As Sector Rotation Continues`, summary: '', author: 'Benzinga Newsdesk', source: 'benzinga',
        url: 'https://www.benzinga.com/news/1', symbols: [m[1]], created_at: '2026-12-21T15:00:00Z', updated_at: '2026-12-21T15:00:00Z' }],
    }
  }
  return undefined
}
