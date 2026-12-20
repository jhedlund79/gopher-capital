// Mirrors HealthResponse in backend/internal/api and docs/openapi.yaml.
export interface Health {
  status: 'ok' | 'degraded'
  version: string
  time: string
  database: 'ok' | 'error'
  schema_version: number
  trading_mode: 'simulation'
  live_trading_enabled: boolean
}
