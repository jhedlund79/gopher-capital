import { Shield, ShieldHalf, Zap } from 'lucide-react'

import { usd } from '@/lib/format'
import type { ProfileChange } from '@/types/api'

export const profileIcons: Record<string, typeof Shield> = { conservative: Shield, balanced: ShieldHalf, aggressive: Zap }

export const riskLabels: Record<string, string> = {
  max_open_positions: 'Max open positions',
  max_exposure_cents: 'Max total exposure',
  max_position_value_cents: 'Max position value',
  risk_per_trade_max_cents: 'Max risk per trade',
  risk_per_trade_min_cents: 'Target risk per trade',
  daily_loss_limit_cents: 'Daily loss shutdown',
  max_trades_per_day: 'Max entries per day',
}

export function fmtValue(c: ProfileChange, v: number | boolean): string {
  if (typeof v === 'boolean') return v ? 'On' : 'Off'
  if (c.money) return usd(v)
  if (c.key === 'momentum_min') return `${(v * 100).toFixed(2)}%`
  return String(v)
}
