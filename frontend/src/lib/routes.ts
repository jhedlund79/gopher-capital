import {
  Activity,
  BarChart3,
  BookOpenText,
  Banknote,
  Building2,
  CalendarClock,
  Bot,
  CandlestickChart,
  FileText,
  FlaskConical,
  type Gauge,
  LayoutDashboard,
  ListOrdered,
  PiggyBank,
  Settings,
  Sparkles,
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
  group: 'Trading' | 'Investing' | 'Research' | 'System'
  /** Extra words the command palette matches on. */
  keywords?: string
}

export const routes: Route[] = [
  { path: '/', title: 'Overview', description: 'Your account today: equity, open positions and what just happened', icon: LayoutDashboard, group: 'Trading', keywords: 'home dashboard equity account' },
  { path: '/trading', title: 'Positions & orders', description: 'What is held now, and every order and fill', icon: ListOrdered, group: 'Trading', keywords: 'fills orders open buy now' },
  { path: '/journal', title: 'Trade journal', description: 'Every closed trade explained: signal, AI review, risk checks, fills and exit', icon: BookOpenText, group: 'Trading', keywords: 'trades closed review why' },
  { path: '/performance', title: 'Performance', description: 'Every strategy next to the S&P 500, and the trading run in detail', icon: BarChart3, group: 'Trading', keywords: 'scoreboard compare spy s&p 500 luck stats returns drawdown profit factor sharpe' },
  { path: '/reports', title: 'Reports', description: 'Daily summaries, the 30-day report and the monthly report', icon: FileText, group: 'Trading', keywords: 'daily monthly final pdf export csv summary phone' },
  { path: '/longterm', title: 'Long-term picks', description: 'Large US stocks to hold for months, ranked by past-price tests and AI-read news. Research only', icon: TrendingUp, group: 'Investing', keywords: 'recommendations recommend invest buy hold long term top 10 stocks spy news axp portfolio' },
  { path: '/portfolios', title: 'Paper portfolios', description: 'Pick your own stocks, trade them with virtual money and compare the results with SPY', icon: Wallet, group: 'Investing', keywords: 'invest paper trade pick stocks buy sell long term medium mix etf dividend growth simulate' },
  { path: '/monthly-investing', title: 'Monthly investing', description: 'Buy a fund or a mix with a set amount every month, on Alpaca paper first and then with real money', icon: PiggyBank, group: 'Investing', keywords: 'real money recurring auto invest dca index fund s&p 500 spy etf mix arm live' },
  { path: '/rsu', title: 'Company stock', description: 'Your RSU vests, cost basis, holding periods, how much of your savings is in one stock, and a sale planner', icon: Building2, group: 'Investing', keywords: 'rsu axp vest american express morgan stanley employee stock basis savings concentration import sell sale planner tax index fund' },
  { path: '/scanner', title: 'Scanner & charts', description: 'The market right now: regime, strategy checks per symbol and price charts', icon: CandlestickChart, group: 'Research', keywords: 'chart candles signals regime news' },
  { path: '/backtest', title: 'Backtesting', description: 'Replay the strategy on history with the same risk rules and costs', icon: FlaskConical, group: 'Research', keywords: 'history replay' },
  { path: '/daily', title: 'Daily strategy', description: 'Slower strategies that decide once a day on free data, tested against SPY. Virtual money only', icon: CalendarClock, group: 'Research', keywords: 'free data iex swing rotation trend etf fund slow cheap spy' },
  { path: '/autopilot', title: 'Autopilot', description: 'Automatic strategy tuning on the full backtest history, with guardrails and one-click revert', icon: WandSparkles, group: 'Research', keywords: 'tuner tune optimize parameters autonomous self-improve walk-forward' },
  { path: '/lab', title: 'Strategy lab', description: 'The local AI designs rule strategies and tests them on history it has not seen', icon: Sparkles, group: 'Research', keywords: 'ai strategy lab rules walk-forward out-of-sample autonomous discover' },
  { path: '/ai', title: 'Local AI', description: 'Model health, every recorded review, and which model has been right most often', icon: Bot, group: 'Research', keywords: 'ollama model models analysis leaderboard shadow compare accuracy' },
  { path: '/controls', title: 'Risk & controls', description: 'Start or stop trading, set limits and see what guards every order', icon: ShieldCheck, group: 'System', keywords: 'start stop pause emergency kill switch limits safeguards costs filters protection' },
  { path: '/real-money', title: 'Real money', description: 'The locked live broker: what it still needs, its limits and how it is armed', icon: Banknote, group: 'System', keywords: 'live trading arm readiness profit check alpaca' },
  { path: '/activity', title: 'Activity log', description: 'Every decision, order, rejection, alert and setting change in one timeline', icon: Activity, group: 'System', keywords: 'audit log events history' },
  { path: '/settings', title: 'Settings', description: 'Watchlist, strategies, local AI, alerts and system health', icon: Settings, group: 'System', keywords: 'config preferences alerts backup symbols watchlist health market data' },
]

export const routeGroups = ['Trading', 'Investing', 'Research', 'System'] as const
