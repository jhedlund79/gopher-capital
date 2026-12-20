import { human } from '@/lib/format'

/** Display name for a backtest variant (a risk profile ID or "current"). */
export const variantLabel = (v: string) => (v === 'current' ? 'Current settings' : human(v))
