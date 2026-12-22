# Gopher Capital

![Cartoon gophers working on a trading floor full of stock charts](docs/images/gopher-trading-floor.jpeg)

Gopher Capital is a stock-trading simulator that runs on your own Mac. It starts with $1,000 of virtual money, trades US stocks on its own for 30 days using market data from Alpaca, and shows you in a dashboard what it bought, what it sold and why.

Fixed rules written in Go make the trades. A local AI model, running in Ollama, reads each proposed trade and can veto it, but it can't place an order, size a trade or change a risk limit. The AI is optional. No cloud AI is used, and everything the app records stays in a SQLite database on your computer.

It trades virtual money by default. A real-money broker is built in but locked, as described under [Safety](#safety).

![The Overview page, with the account value, today's result and the equity chart](docs/screenshots/overview-dark.png)

_The dashboard with sample data._

## What it does

### Trading

- Checks a watchlist, plus up to 10 stocks a day from Alpaca's most-active and top-gainer lists, and trades momentum on 5-minute bars. An opening-range breakout strategy is included but off by default.
- Closes every position before the market does. By default it holds at most two stocks, puts no more than $500 to work, risks up to $5 a trade and stops for the day after losing $10.
- Stops buying when the S&P 500 looks weak, and skips a stock on the day the news says it reports earnings.
- Fills orders in its own simulator, or sends them to an Alpaca paper account.

### Research

- **Backtesting** replays the strategies on past prices, with trading costs estimated for each stock.
- **Autopilot** tests small changes to the strategy settings and keeps one only if it does better on data it wasn't tuned on. It undoes changes that go badly.
- **Strategy lab** lets the local AI suggest new strategies as a list of rules. The app tests the rules and never runs code the AI writes.
- **Performance, trade journal and reports** cover every trade, including the reason for it and the AI's opinion.

## New in December 2026

- **Paper portfolios:** pick your own stocks or start from a ready-made mix, and run up to 20 portfolios side by side. Each is compared with putting the same money in SPY, an S&P 500 fund. A portfolio can run for a fixed time, such as 30 days.
- **Daily strategy:** four simple rules that decide once a day, after the close, so they work with Alpaca's free data. One of them just buys the S&P 500 and holds it.
- **Long-term picks:** a monthly top 10 from about 110 large US stocks, scored on price history and recent news. You can follow the list with virtual money. It's for research and isn't financial advice.
- **Company stock:** tracks RSU vests, taxes withheld, sales and holding periods. You can import CSV or Excel files downloaded from Morgan Stanley at Work, and the app never asks for that login.
- **Monthly report:** compares the month's results with the S&P 500 and can be sent to your phone.
- **Profit check:** the real-money checklist now needs a finished run of at least 30 days that made money after costs, including market data, and beat SPY.
- **Trade protection:** a stop that rises with the price, and a limit on holding stocks that move together. Both are off until you turn them on in Settings.
- **New name and gopher icon:** the app was called MicroTrader AI until 2026-12-22. The repo, folder, database, services, logs and settings keep the `microtrader` name so existing installs keep working.

## How it has done so far

Not well enough to trust with real money. In a backtest of 2026, the intraday strategy lost 24.9%, and trading costs were about as large as the loss. From 2017 to 2026 the best of the three daily rules made 9.0% a year, while SPY made 14.2%. The details are in [DECISIONS.md](DECISIONS.md) under D-067. A 30-day run on an Alpaca paper account is in progress and ends on 2027-01-19.

## Safety

- Real-money trading is off. It needs two settings in `.env`, live keys in the macOS Keychain, and every item on a readiness checklist met. You then have to switch off a dry-run setting that blocks all orders, and type a phrase to arm it. The money at risk is capped at $100 unless you change it.
- A kill switch blocks new trades from the dashboard, the terminal or, once set up, your phone. Daily, weekly and total loss limits also stop trading.
- On an Alpaca account, each open position has a stop order waiting at Alpaca, so it stays protected if the Mac goes offline.
- The app only listens on `127.0.0.1`, and API keys never reach the dashboard or the AI.

## Project documents

- Product requirements: [PROJECT.md](PROJECT.md)
- Phases and status: [ROADMAP.md](ROADMAP.md) · [PROGRESS.md](PROGRESS.md)
- Why things are the way they are: [DECISIONS.md](DECISIONS.md)
- Working with Claude Code: [CLAUDE.md](CLAUDE.md) · [NEXT_SESSION.md](NEXT_SESSION.md)

## Prerequisites

| Tool | Version | Install (macOS) |
|---|---|---|
| Go | 1.27+ (older Go auto-downloads 1.27 via `GOTOOLCHAIN=auto`) | `brew install go` |
| Node.js | 22.12+ (26 LTS recommended) | `brew install node` |
| pnpm | 12 | `npm install -g pnpm@12` |
| Docker Desktop | optional, for `docker compose` | docker.com |
| Ollama | optional, for the local AI | `brew install ollama` |

## Development

All commands run from the repository root.

```bash
make setup          # creates .env from .env.example and installs frontend deps
# edit .env and set API_TOKEN (e.g. `openssl rand -hex 32`)

make dev            # backend + dashboard together; Ctrl-C stops both

# or separately, in two terminals:
make run-backend    # API on http://127.0.0.1:8080  (SQLite at ./data/microtrader.db)
make run-frontend   # dashboard on http://127.0.0.1:5173
```

If `pnpm --version` is not 12.x (for example an older pnpm, or Corepack failing with
`Cannot find module .../pnpm.cjs`), run `corepack disable pnpm`, then
`npm install -g pnpm@12.30.1` (or `pnpm self-update 12.30.1`), open a new terminal
and run `make setup` again.

The backend creates `./data/` and applies database migrations automatically on start. Check it:

```bash
curl http://127.0.0.1:8080/api/v1/health
# {"status":"ok","database":"ok","schema_version":1,"trading_mode":"simulation","live_trading_enabled":false,...}
```

The Vite dev server proxies `/api` to the backend, so the dashboard needs no extra config.

### Tests and lint

```bash
make test           # go vet + go test, TypeScript typecheck + Vitest
make lint           # gofmt check + oxlint
```

### Docker Compose (backend + frontend)

```bash
make docker-up      # dashboard http://127.0.0.1:3000, API http://127.0.0.1:8080
make docker-down
```

- Ports are published on `127.0.0.1` only.
- The container database lives in the `microtrader-data` Docker volume, separate from `./data/` used by native runs.
- Ollama is **not** containerized: run it natively on macOS for Apple GPU acceleration. Containers reach it at `host.docker.internal:11434`.

### Start at login (macOS launchd)

```bash
make install-agents   # builds, then starts the app now and at every login
make agents-status    # agent state, and whether the backend and Ollama answer
make uninstall-agents # stops and removes the agents (logs are kept)
```

- `com.microtrader.server` runs `backend/bin/server` in single-process production mode: the API **and** the built
  dashboard on http://127.0.0.1:8080 (`FRONTEND_DIR=frontend/dist`). It reads `.env` itself; the agent files hold no secrets.
- `com.microtrader.ollama` runs the Homebrew `ollama serve` on `127.0.0.1:11434`. It is skipped when Ollama is not installed
  or another Ollama (brew services, Ollama.app) already answers; `OLLAMA_AGENT=1 make install-agents` forces it, `OLLAMA_AGENT=0` skips it.
- Both use `RunAtLoad` + `KeepAlive` (restarted if they exit), logs in `~/Library/Logs/MicroTrader`.
- Re-run `make install-agents` after pulling changes (it rebuilds and reloads). Stop the agents before `make dev`, which needs the same port.
- The dashboard can be installed as an app from the browser (Chrome: install icon in the address bar; Safari: File → Add to Dock).
  Its service worker caches only the app shell, never API data; with the server down it shows "Server unreachable".

### Running unattended

See [docs/runbook.md](docs/runbook.md) for the full operator guide. In short: `make mac-setup APPLY=1` (no sleep, restart after
power loss), set `HEARTBEAT_URL` (outside dead-man check) and `REMOTE_KILL_TOPIC`/`REMOTE_KILL_SECRET` (kill switch from your phone),
upgrade with `make upgrade` (backup, tests, restart, health wait) and undo with `make rollback`. Settings → Unattended operation shows
the heartbeat, phone kill switch, self-checks and paper-vs-sim fill calibration; Settings → Safeguards shows the account loss limits,
order-rate breaker and broker-held stops. `CONTINUOUS=1 make sim-start` (or the dashboard switch) starts a session with no planned end.

### First-run setup

The dashboard opens a setup checklist while anything is missing (API token, Alpaca paper keys, market data reachable,
calendar synced, Ollama running, model installed, watchlist, alerts), with the exact command to fix each step and a re-check
button. Hide it with "Don't open this automatically"; reopen it from Settings or the command palette (⌘K → "setup").
`GET /api/v1/setup/status` reports only booleans and short messages, never key values.

## Configuration

Settings come from environment variables, optionally loaded from `.env` (real environment variables win). See [.env.example](.env.example).

| Variable | Default | Notes |
|---|---|---|
| `APP_HOST` / `APP_PORT` | `127.0.0.1` / `8080` | Keep localhost |
| `DATABASE_PATH` | `./data/microtrader.db` | |
| `API_TOKEN` | empty | Required for any POST/PUT/PATCH/DELETE. Empty ⇒ those are refused |
| `LOG_LEVEL` | `info` | debug, info, warn, error |
| `TRADING_MODE` | `simulation` | `simulation`, `paper` or `live`. `paper` sends orders to Alpaca's paper account only with `PAPER_BROKER_ENABLED=true` |
| `LIVE_TRADING_ENABLED` | `false` | Real money. Only accepted with `TRADING_MODE=live`; see [the runbook](docs/runbook.md) |
| `FRONTEND_DIR` | empty | Also serve the built dashboard (e.g. `frontend/dist`) from the API server; set by the launchd agent |

Never commit `.env` or real API keys.

## API

Prefix `/api/v1`. Spec: [docs/openapi.yaml](docs/openapi.yaml). State-changing calls need `Authorization: Bearer $API_TOKEN`; denials are logged to the `audit_events` table.

## Layout

```
backend/    Go modular monolith (cmd/server, internal/{app,api,config,logging,storage})
frontend/   React + TypeScript + Vite + Tailwind
docs/       OpenAPI spec
scripts/    helper scripts
data/       local SQLite (gitignored)
```
