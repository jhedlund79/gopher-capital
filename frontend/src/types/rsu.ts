export interface RsuVest {
  id: number
  date: string
  grant: string
  shares: number
  withheld: number
  withheld_known: boolean // false: 0 only because it is not known yet
  price: number // dollars; 0 = not known
  source: 'manual' | 'import'
}

export interface RsuSale {
  id: number
  vest_id: number
  date: string
  shares: number
  proceeds_cents: number
  source: 'manual' | 'import'
}

export interface RsuLot extends RsuVest {
  upcoming: boolean
  sold: number
  held: number
  income_cents: number
  basis_cents: number
  value_cents: number
  gain_cents: number | null
  long_term_on: string
  long_term: boolean
  days_to_long_term: number
  needs_price: boolean
  sales: (RsuSale & { gain_cents: number | null; long_term: boolean })[]
}

export interface RsuView {
  settings: { symbol: string; other_savings_cents: number | null }
  quote: { price: number; date: string }
  quote_error?: string
  split_note?: string
  today: string
  lots: RsuLot[]
  totals: {
    held: number
    value_cents: number
    basis_cents: number
    long_term_held: number
    long_term_gain_cents: number
    short_term_held: number
    short_term_gain_cents: number
    missing_price: number
    missing_withheld: number
    upcoming_shares: number
    upcoming_value_cents: number
    next_vest?: string
    share_of_savings: number | null
  }
}

export interface RsuPlan {
  kind: 'vests' | 'sales'
  adds: number
  updates: number
  same: number
  skips: number
  applied: boolean
  changes: { sheet?: string; line: number; action: 'add' | 'update' | 'same' | 'skip'; reason?: string; vest?: RsuVest; sale?: RsuSale; of?: string }[]
}
