import type { MarketContext, NewsList, SymbolNews } from '@/types/marketContext'

export const marketContext: MarketContext = {
  regime: {
    level: 'neutral',
    enabled: true,
    as_of: '2026-12-21T17:00:00Z',
    summary: 'Neutral: caution: drawdown past 0.75% (SPY); uptrend: price above both EMAs and the fast EMA above the slow (QQQ)',
    effect: 'new entries at full size',
    size_pct: 100,
    blocks_entries: false,
    readings: [
      { symbol: 'SPY', level: 'neutral', price: 598.42, price_source: 'intraday', ema_fast: 596.1, ema_slow: 588.75, prev_close: 603.2, day_high: 604.05,
        drawdown_pct: -0.93, daily_bars: 140,
        reasons: ['SPY 598.42 is above its 20-day EMA 596.10 and above its 50-day EMA 588.75', 'intraday drawdown -0.93% from 604.05', 'caution: drawdown past 0.75%'] },
      { symbol: 'QQQ', level: 'risk_on', price: 521.3, price_source: 'intraday', ema_fast: 515.8, ema_slow: 507.2, prev_close: 522.9, day_high: 524.1,
        drawdown_pct: -0.53, daily_bars: 140,
        reasons: ['QQQ 521.30 is above its 20-day EMA 515.80 and above its 50-day EMA 507.20', 'intraday drawdown -0.53% from 524.10', 'uptrend: price above both EMAs and the fast EMA above the slow'] },
    ],
  },
  regime_config: { enabled: true, symbols: ['SPY', 'QQQ'], fast_ema: 20, slow_ema: 50, risk_off_drawdown_pct: 1.5, caution_drawdown_pct: 0.75,
    risk_off_action: 'block', risk_off_size_pct: 50, neutral_size_pct: 100 },
  news_config: { enabled: true, skip_earnings_day: true, refresh_minutes: 15, lookback_hours: 72, major_news_count: 5, ai_headlines: 5 },
  news_available: true,
}

const art = (id: number, headline: string, created: string, symbols: string[], url = `https://www.benzinga.com/news/${id}`) => ({
  id, headline, summary: '', author: 'Benzinga Newsdesk', source: 'benzinga', url, symbols, created_at: created, updated_at: created,
})

export const symbolNews: SymbolNews[] = [
  { symbol: 'NVDA', fetched_at: '2026-12-21T16:55:00Z',
    flags: { earnings_today: true, earnings_soon: false, major_news: false, count_24h: 4,
      reasons: ['earnings released since the last close: “NVIDIA Reports Record Q4 Revenue Of $68B, EPS Beats Estimates”'], latest_at: '2026-12-21T15:10:00Z' },
    articles: [
      art(9105, 'NVIDIA Shares Rise Premarket After Record Data Center Sales', '2026-12-21T15:10:00Z', ['NVDA']),
      art(9101, 'NVIDIA Reports Record Q4 Revenue Of $68B, EPS Beats Estimates', '2026-12-20T21:20:00Z', ['NVDA']),
      art(9099, 'Chip Stocks Rally As Treasury Yields Ease', '2026-12-20T18:00:00Z', ['NVDA', 'AMD', 'AVGO', 'SMH']),
      art(9090, 'NVIDIA Q4 Earnings Preview: What To Expect After The Bell', '2026-12-20T13:00:00Z', ['NVDA'], ''),
    ] },
  { symbol: 'AAPL', fetched_at: '2026-12-21T16:55:00Z',
    flags: { earnings_today: false, earnings_soon: true, major_news: true, count_24h: 6,
      reasons: ['earnings coming up: “Apple Q1 Earnings Preview: What To Expect From The iPhone Maker”', 'major news: “Apple Downgraded At Example Securities On China Demand”', '6 headlines in the last 24 hours'] },
    articles: [
      art(9200, 'Apple Downgraded At Example Securities On China Demand', '2026-12-21T14:05:00Z', ['AAPL']),
      art(9198, 'Apple Q1 Earnings Preview: What To Expect From The iPhone Maker', '2026-12-21T12:30:00Z', ['AAPL']),
    ] },
  { symbol: 'MSFT', fetched_at: '2026-12-21T16:55:00Z', flags: { earnings_today: false, earnings_soon: false, major_news: false, count_24h: 1, reasons: [] },
    articles: [art(9300, 'Microsoft Announces New Data Center Investment In Ohio', '2026-12-21T13:00:00Z', ['MSFT'])] },
  { symbol: 'SPY', fetched_at: '2026-12-21T16:55:00Z', flags: { earnings_today: false, earnings_soon: false, major_news: false, count_24h: 0, reasons: [] }, articles: [] },
]

export const newsList: NewsList = { symbols: symbolNews, available: true, config: marketContext.news_config }
