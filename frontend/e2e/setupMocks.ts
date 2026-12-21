// GET /setup/status fixtures. The default is "all done" so other screenshots
// never show the first-run wizard.
const steps = (ok: Record<string, boolean>) => [
  { id: 'api_token', title: 'API token', required: true, ok: ok.api_token ?? true,
    message: ok.api_token === false ? 'API_TOKEN is empty, so starting or changing anything is refused.' : 'API_TOKEN is set; the dashboard can control the simulation.' },
  { id: 'alpaca_keys', title: 'Alpaca paper keys', required: true, ok: ok.alpaca_keys ?? true,
    message: ok.alpaca_keys === false ? 'ALPACA_API_KEY and ALPACA_SECRET_KEY are not set.' : 'Alpaca keys are set in .env.' },
  { id: 'market_data', title: 'Market data reachable', required: true, ok: ok.market_data ?? true, skipped: ok.alpaca_keys === false,
    message: ok.alpaca_keys === false ? 'Needs Alpaca keys first.' : 'Alpaca answered a quote request.' },
  { id: 'calendar', title: 'Trading calendar synced', required: true, ok: ok.calendar ?? true,
    message: ok.calendar === false ? 'No market sessions stored yet.' : 'Market sessions stored through 2027-01-20.' },
  { id: 'ollama', title: 'Ollama running', required: true, ok: ok.ollama ?? true,
    message: ok.ollama === false ? 'Ollama is not reachable: Get "http://localhost:11434/api/tags": connection refused' : 'Ollama answered with 2 installed model(s).' },
  { id: 'ai_model', title: 'AI model installed', required: true, ok: ok.ai_model ?? true, skipped: ok.ollama === false,
    message: ok.ollama === false ? 'Needs Ollama running first.' : 'Model qwen3.8:27b is installed.' },
  { id: 'watchlist', title: 'Watchlist', required: true, ok: true, message: '11 symbols (the default list); review them in Settings.' },
  { id: 'alerts', title: 'Alerts', required: false, ok: ok.alerts ?? true,
    message: ok.alerts === false ? 'No alert channel is on.' : 'On: desktop notifications.' },
]

export function setupStatus(ok: Record<string, boolean> = {}) {
  const s = steps(ok)
  return { complete: s.every((x) => x.ok || !x.required), all_ok: s.every((x) => x.ok), checked_at: '2026-12-21T17:00:00Z', steps: s }
}

/** A fresh install: no keys, Ollama stopped, no calendar, no alerts. */
export const freshSetup = () =>
  setupStatus({ alpaca_keys: false, market_data: false, calendar: false, ollama: false, ai_model: false, alerts: false })
