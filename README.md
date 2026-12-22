# Gopher Capital

![Cartoon gophers working on a trading floor full of stock charts](docs/images/gopher-trading-floor.jpeg)

A local-first, autonomous **simulated** stock-trading research system. $1,000 virtual capital, 30-day forward simulation, local AI via Ollama, Go backend, React dashboard, SQLite. **No real-money trading.**

The app was called MicroTrader AI until 2026-12-22. The repo, folder, database, services, logs and settings keep the `microtrader` name so running installs are not disturbed.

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
| Ollama | not needed until Phase 4 | `brew install ollama` |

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
| `TRADING_MODE` | `simulation` | Only `simulation` is accepted |
| `LIVE_TRADING_ENABLED` | `false` | `true` is rejected at startup |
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
