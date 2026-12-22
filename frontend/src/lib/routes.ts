import {
  Activity,
  BarChart3,
  BookOpenText,
  Building2,
  CalendarClock,
  Bot,
  CandlestickChart,
  FileText,
  FlaskConical,
  type Gauge,
  LayoutDashboard,
  ListOrdered,
  Settings,
  Sparkles,
  Trophy,
  WandSparkles,
  ShieldCheck,
  TrendingUp,
  Wallet,
} from 'lucide-react'

export interface Route {
  path: string
  title: string
  description: string
  icon: typeof Gauge
  group: 'Trading' | 'Analysis' | 'Research' | 'System'
  /** Extra words the command palette matches on. */
  keywords?: string
}

export const routes: Route[] = [
  { path: '/', title: 'Overview', description: 'Account, equity and what happened today', icon: LayoutDashboard, group: 'Trading', keywords: 'home dashboard equity' },
  { path: '/trading', title: 'Positions & orders', description: 'Positions, orders, closed trades and fills', icon: ListOrdered, group: 'Trading', keywords: 'fills orders' },
  { path: '/performance', title: 'Performance', description: 'Returns, win rate, drawdown and costs for the simulation', icon: BarChart3, group: 'Analysis', keywords: 'stats returns drawdown profit factor sharpe' },
  { path: '/journal', title: 'Trade journal', description: 'Every trade explained: signal, AI review, risk checks, fills and exit', icon: BookOpenText, group: 'Analysis', keywords: 'trades review why' },
  { path: '/reports', title: 'Reports', description: 'Daily summaries, the 30-day report and the monthly report', icon: FileText, group: 'Analysis', keywords: 'daily monthly final pdf export csv summary phone' },
  { path: '/scanner', title: 'Scanner & charts', description: 'Strategy evaluation per symbol and price charts', icon: CandlestickChart, group: 'Research', keywords: 'chart candles signals' },
  { path: '/backtest', title: 'Backtesting', description: 'Replay the strategy on history with the same risk rules and costs', icon: FlaskConical, group: 'Research', keywords: 'history replay' },
  { path: '/longterm', title: 'Long-term picks', description: 'Buy recommendations for large US stocks to hold for months, from past-price tests and AI-read news. Research only', icon: TrendingUp, group: 'Research', keywords: 'recommendations recommend invest buy hold long term top 10 stocks spy news axp portfolio' },
  { path: '/portfolios', title: 'Paper portfolios', description: 'Pick your own stocks, buy and sell them with virtual money, and compare several portfolios with SPY', icon: Wallet, group: 'Research', keywords: 'invest paper trade pick stocks buy sell long term medium mix etf dividend growth simulate' },
  { path: '/daily', title: 'Daily strategy', description: 'Slower strategies that decide once a day on free data, tested against SPY and the current strategy. Virtual money only', icon: CalendarClock, group: 'Research', keywords: 'free data iex swing rotation trend etf fund slow cheap spy' },
  { path: '/rsu', title: 'Company stock', description: 'Your RSU vests, cost basis, holding periods and how much of your savings is in one stock', icon: Building2, group: 'Analysis', keywords: 'rsu axp vest american express morgan stanley employee stock basis savings concentration import' },
  { path: '/autopilot', title: 'Autopilot', description: 'Automatic strategy tuning on the full backtest history, with guardrails, rollback and one-click revert', icon: WandSparkles, group: 'Research', keywords: 'tuner tune optimize parameters autonomous self-improve walk-forward' },
  { path: '/lab', title: 'Strategy lab', description: 'The local AI designs rule strategies and tests them on all stored history, in and out of sample', icon: Sparkles, group: 'Research', keywords: 'ai strategy lab rules walk-forward out-of-sample autonomous discover' },
  { path: '/ai', title: 'Local AI', description: 'Model health and every recorded analysis', icon: Bot, group: 'Research', keywords: 'ollama model analysis' },
  { path: '/ai-models', title: 'AI models', description: 'Leaderboard: the configured model and shadow models scored against what actually happened', icon: Trophy, group: 'Research', keywords: 'leaderboard shadow compare accuracy ollama' },
  { path: '/activity', title: 'Activity log', description: 'Every decision, order, rejection, alert and setting change in one timeline', icon: Activity, group: 'System', keywords: 'audit log events history' },
  { path: '/controls', title: 'Risk & controls', description: 'Start or stop the simulation, limits and execution model', icon: ShieldCheck, group: 'System', keywords: 'start stop pause emergency' },
  { path: '/settings', title: 'Settings', description: 'Symbols, risk limits, local AI, strategy, alerts and backups', icon: Settings, group: 'System', keywords: 'config preferences alerts backup symbols watchlist' },
]

export const routeGroups = ['Trading', 'Analysis', 'Research', 'System'] as const
