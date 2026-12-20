import { Bot, FlaskConical, CandlestickChart, type Gauge, LayoutDashboard, ListOrdered, ShieldCheck } from 'lucide-react'

export interface Route {
  path: string
  title: string
  description: string
  icon: typeof Gauge
  group: 'Trading' | 'Research' | 'System'
}

export const routes: Route[] = [
  { path: '/', title: 'Overview', description: 'Account, equity and what happened today', icon: LayoutDashboard, group: 'Trading' },
  { path: '/trading', title: 'Positions & orders', description: 'Positions, orders, closed trades and fills', icon: ListOrdered, group: 'Trading' },
  { path: '/scanner', title: 'Scanner & charts', description: 'Strategy evaluation per symbol and price charts', icon: CandlestickChart, group: 'Research' },
  { path: '/backtest', title: 'Backtesting', description: 'Replay history through the strategy, risk rules and simulated broker', icon: FlaskConical, group: 'Research' },
  { path: '/ai', title: 'Local AI', description: 'Model health and every recorded analysis', icon: Bot, group: 'Research' },
  { path: '/controls', title: 'Risk & controls', description: 'Start or stop the simulation, limits and execution model', icon: ShieldCheck, group: 'System' },
]

