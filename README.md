# Gopher Capital

![Cartoon gophers working on a trading floor full of stock charts](docs/images/gopher-trading-floor.jpeg)

Gopher Capital is a stock-trading simulator that runs on your own Mac. You give it $1,000 of virtual money and it trades US stocks on its own for 30 days, using market data from Alpaca. A dashboard shows every trade and the reason for it.

The trading decisions come from fixed rules written in Go. If you run a local AI model in Ollama, it reads each proposed trade and can veto it (or only comment, with `AI_MODE=advisory`). It can't place an order, size a trade or change a risk limit. The app uses no cloud AI, and everything it records stays in a SQLite database on your computer.

A real-money broker is built in, but it is locked and off by default. [Safety](#safety) explains what it takes to unlock it.

![The Overview page, with the account value, today's result and the equity chart](docs/screenshots/overview-dark.png)

_The dashboard with sample data._

## What it does

### Trading

The app checks a watchlist, plus up to 10 stocks a day from Alpaca's most-active and top-gainer lists, and trades momentum on 5-minute bars. There is also an opening-range breakout strategy, which is off by default. Orders are filled in the app's own simulator or sent to an Alpaca paper account.

With the default limits it holds at most two stocks, puts no more than $500 to work and risks up to $5 a trade. It stops for the day after losing $10, and it closes every position before the market does. It won't buy while the S&P 500 looks weak, and it skips a stock on the day the news says it reports earnings.

### Research

- You can backtest the strategies on past prices, with trading costs estimated for each stock.
- Autopilot tries small changes to the strategy settings. It keeps a change only if it does better on data it wasn't tuned on, and undoes it if it goes badly later.
- In the strategy lab, the local AI suggests new strategies as lists of rules for the app to test. The app never runs code the AI writes.
- The scoreboard on the performance page puts every strategy next to the S&P 500 after costs, and shows how much of the difference could be luck.
- The performance page, trade journal and reports cover every trade, with the reason for it and the AI's opinion.

## New in December 2026

- You can build paper portfolios from your own picks or a ready-made mix and run up to 20 side by side. Each one is compared with putting the same money in SPY, an S&P 500 fund. A portfolio can also run for a fixed time, such as 30 days.
- Buy now buys for a paper portfolio at the current price while the market is open, so you don't have to wait for the close. Once you trade real money, you can also buy and sell stocks yourself under Positions & orders.
- The daily strategy page has four simple rules that decide once a day, after the close, so Alpaca's free data is enough. One of them just buys the S&P 500 and holds it.
- Long-term picks ranks about 110 large US stocks each month on price history and recent news, and lists the top 10. You can follow the list with virtual money. It's research, not financial advice.
- Each stock on that list is now marked Buy or Watch, with the reasons. A Buy needs a ranking that has beaten SPY and the average stock on the list in tests on past prices, plus recent news that the local AI rates as good or neutral. If the test or the news check is missing, the stock stays on Watch. The app follows every Buy for six months to see how it did against SPY.
- Monthly investing buys an S&P 500 fund, or a mix you choose, with the same amount every month and keeps it. You can have several plans side by side. It uses its own Alpaca account, paper first. It can use real money later, with its own lock and spending limit, and it doesn't need the paid data feed.
- The company stock page tracks RSU vests, taxes withheld, sales and holding periods. It imports CSV or Excel files you download from Morgan Stanley at Work and never asks for that login. Its sale planner estimates the tax on selling shares and compares keeping them with moving the money into an index fund. It's a calculator with your own tax rates: it can't sell anything, and it isn't tax advice.
- After each trading day, one card on your phone shows how every running strategy did. It needs a free [ntfy](https://ntfy.sh) topic in Settings.
- A monthly report compares your results with the S&P 500 and can be sent to your phone.
- The real-money checklist has a new profit check. It needs a finished run of at least 30 days that beat SPY and made money after costs, including market data.
- Two optional protections are under Risk & controls → Limits, both off by default: a stop that rises with the price, and a limit on holding stocks that move together.
- The dashboard has been reorganized so each section is on one page. Long pages are split into tabs, and real-money trading has its own page.
- The app is now called Gopher Capital and has a gopher icon.

## Results so far

The results don't justify using real money yet. In a backtest of 2026 the intraday strategy lost 24.9%, and its trading costs were about as large as the loss. The best of the three daily rules tested from 2017 to 2026 made 9.0% a year, while SPY made 14.2%. [DECISIONS.md](DECISIONS.md) has the details under D-067. The long-term ranking did better over five years of past prices: its picks gained 12.8% on average over six months, against 7.3% for SPY. Only 51% of them beat SPY, so a few big winners made the difference, and the test uses today's large companies, which flatters the result (D-071). A 30-day run on an Alpaca paper account is in progress and ends on 2027-01-21.

## Safety

To trade real money you need two settings in `.env`, live keys in the macOS Keychain and every item on a readiness checklist met. You then have to switch off a dry-run setting that blocks all orders, and type a phrase to arm it. The money at risk is capped at $1,000 for the strategy and another $1,000 for stocks you buy yourself. You can change both limits on the Real money page, and raising either one means arming again.

Monthly investing has a separate lock. It needs its own live Alpaca account, a month bought on paper first and a typed phrase that names the monthly amount of all plans and their total limit. [The runbook](docs/runbook.md) has the steps. The kill switch stops its purchases but doesn't sell what it holds, and it has no loss limit: a fund you keep for years can fall a lot in between.

A kill switch blocks new trades from the dashboard, the terminal or, once you set it up, your phone. Trading also stops at a daily or weekly loss limit, or when the account falls too far from its peak. On an Alpaca account, each position the strategy opens has a stop order waiting at Alpaca, so it stays protected if the Mac goes offline.

With real money, the app never puts a stop order on stocks you bought yourself, and no loss limit sells them. They are sold only when you sell them, or when you use the emergency stop or the kill switch to close everything.

The app listens only on `127.0.0.1` by default, and your Alpaca keys never reach the dashboard or the AI.

## Architecture

```mermaid
flowchart LR
  User[User / operator]
  Dashboard[React dashboard]
  Launchd[macOS launchd / CLI]

  subgraph Backend[Go modular monolith]
    API[REST API<br/>/api/v1]
    App[Application services<br/>scheduler, research, controls]
    Trading[Trading core<br/>strategy, risk, execution]
    Backtest[Backtesting]
  end

  DB[(SQLite)]
  AlpacaData[Alpaca market data<br/>read-only]
  Ollama[Ollama<br/>local AI]
  Sim[Native simulation broker]
  Paper[Alpaca paper broker]
  Live[Locked live broker]
  Alerts[macOS / ntfy alerts]

  User --> Dashboard
  User --> Launchd
  Dashboard -->|HTTP + bearer auth| API
  Launchd -->|runs and schedules| App
  API --> App
  App --> Trading
  App --> Backtest
  App --> DB
  Trading -->|validates and sizes| DB
  Backtest --> DB
  App -->|market bars, quotes, calendar| AlpacaData
  Trading -->|advisory analysis| Ollama
  Trading --> Sim
  Trading -->|paper mode| Paper
  Trading -->|live mode, explicitly armed| Live
  App --> Alerts

  classDef external fill:#f5f5f5,stroke:#737373,color:#171717;
  classDef control fill:#e5e5e5,stroke:#525252,color:#171717;
  class AlpacaData,Ollama,DB,Alerts external;
  class Live control;
```

The React dashboard and operator commands both reach the same Go application. The backend owns scheduling, research, strategy, risk, execution, reporting, and persistent state. Alpaca is read-only market-data infrastructure; broker implementations receive orders only after backend risk checks. The locked live broker remains disabled unless Jason explicitly enables and arms it.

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
make run-backend    # API on http://127.0.0.1:8080  (SQLite at ./data/gopher-capital.db)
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
- The container database lives in the `gopher-capital-data` Docker volume, separate from `./data/` used by native runs.
- Ollama is **not** containerized: run it natively on macOS for Apple GPU acceleration. Containers reach it at `host.docker.internal:11434`.

### Start at login (macOS launchd)

```bash
make install-agents   # builds, then starts the app now and at every login
make agents-status    # agent state, and whether the backend and Ollama answer
make uninstall-agents # stops and removes the agents (logs are kept)
```

- `com.gophercapital.server` runs `backend/bin/server` in single-process production mode: the API **and** the built
  dashboard on http://127.0.0.1:8080 (`FRONTEND_DIR=frontend/dist`). It reads `.env` itself; the agent files hold no secrets.
- `com.gophercapital.ollama` runs the Homebrew `ollama serve` on `127.0.0.1:11434`. It is skipped when Ollama is not installed
  or another Ollama (brew services, Ollama.app) already answers; `OLLAMA_AGENT=1 make install-agents` forces it, `OLLAMA_AGENT=0` skips it.
- Both use `RunAtLoad` + `KeepAlive` (restarted if they exit), logs in `~/Library/Logs/GopherCapital`.
- Re-run `make install-agents` after pulling changes (it rebuilds and reloads). Stop the agents before `make dev`, which needs the same port.
- The dashboard can be installed as an app from the browser (Chrome: install icon in the address bar; Safari: File → Add to Dock).
  Its service worker caches only the app shell, never API data; with the server down it shows "Server unreachable".

### Running unattended

See [docs/runbook.md](docs/runbook.md) for the full operator guide. In short: `make mac-setup APPLY=1` (no sleep, restart after
power loss), set `HEARTBEAT_URL` (outside dead-man check) and `REMOTE_KILL_TOPIC`/`REMOTE_KILL_SECRET` (kill switch from your phone),
upgrade with `make upgrade` (backup, tests, restart, health wait) and undo with `make rollback`. Settings → System → Unattended operation shows
the heartbeat, phone kill switch and self-checks; Risk & controls → Costs & fills shows how paper fills compare with the simulator, and → Safeguards shows the account loss limits,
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
| `DATABASE_PATH` | `./data/gopher-capital.db` | |
| `API_TOKEN` | empty | Required for any POST/PUT/PATCH/DELETE. Empty ⇒ those are refused |
| `LOG_LEVEL` | `info` | debug, info, warn, error |
| `TRADING_MODE` | `simulation` | `simulation`, `paper` or `live`. `paper` sends orders to Alpaca's paper account only with `PAPER_BROKER_ENABLED=true` |
| `LIVE_TRADING_ENABLED` | `false` | Real money. Only accepted with `TRADING_MODE=live`; see [the runbook](docs/runbook.md) |
| `AUTOINVEST_MODE` | `off` | Monthly investing: `off`, `paper` or `live`, in its own Alpaca account; see [the runbook](docs/runbook.md) |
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
