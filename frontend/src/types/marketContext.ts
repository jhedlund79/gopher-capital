// Market regime and news types (GET /api/v1/market-context, /api/v1/news).

export type RegimeLevel = 'risk_on' | 'neutral' | 'risk_off' | 'unknown'

export interface RegimeConfig {
  enabled: boolean
  symbols: string[]
  fast_ema: number
  slow_ema: number
  risk_off_drawdown_pct: number
  caution_drawdown_pct: number
  risk_off_action: 'block' | 'shrink'
  risk_off_size_pct: number
  neutral_size_pct: number
}

export interface RegimeReading {
  symbol: string
  level: RegimeLevel
  price: number
  price_source: 'intraday' | 'previous_close'
  ema_fast: number
  ema_slow: number
  prev_close: number
  day_high: number
  drawdown_pct: number
  daily_bars: number
  reasons: string[]
}

export interface Regime {
  level: RegimeLevel
  enabled: boolean
  as_of: string
  summary: string
  effect: string
  size_pct: number
  blocks_entries: boolean
  readings: RegimeReading[]
}

export interface NewsConfig {
  enabled: boolean
  skip_earnings_day: boolean
  refresh_minutes: number
  lookback_hours: number
  major_news_count: number
  ai_headlines: number
}

export interface MarketContext {
  regime: Regime
  regime_config: RegimeConfig
  news_config: NewsConfig
  news_available: boolean
}

export interface NewsArticle {
  id: number
  headline: string
  summary: string
  author: string
  source: string
  url: string
  symbols: string[]
  created_at: string
  updated_at: string
}

export interface NewsFlags {
  earnings_today: boolean
  earnings_soon: boolean
  major_news: boolean
  count_24h: number
  reasons: string[]
  latest_at?: string
}

export interface SymbolNews {
  symbol: string
  flags: NewsFlags
  articles: NewsArticle[]
  fetched_at?: string
  error?: string
}

export interface NewsList {
  symbols: SymbolNews[]
  available: boolean
  config: NewsConfig
}
