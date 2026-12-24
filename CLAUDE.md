# CLAUDE.md — permanent instructions for Claude Code

## Start of every session (resume protocol)

1. Read `CLAUDE.md` (this file) and `NEXT_SESSION.md`. Read `PROGRESS.md`, `ROADMAP.md`, `DECISIONS.md` and the relevant parts of `PROJECT.md` only as needed.
2. Run `git status` and `git log --oneline -15`.
3. Inspect only the code and tests relevant to the next task.
4. If docs and code disagree, trust the code and tests, fix the docs, then continue.
5. Continue from the **Next exact task** in `NEXT_SESSION.md`. Do not restart the project, regenerate completed files, or repeat completed phases.

## Checkpoint rules (mandatory, after EVERY meaningful task — not only at session end)

1. Update `PROGRESS.md` (completed / in progress / remaining / test results / files changed / next task).
2. Update `NEXT_SESSION.md` (short, immediately usable handoff).
3. Update `ROADMAP.md` if a milestone status changed.
4. Record decisions in `DECISIONS.md`.
5. Run the relevant tests and record the result.
6. Commit completed work to Git with a clear message.

Never leave the only copy of important work in conversation context. When usage limits approach: finish the current safe operation, don't start a large task, save, test, update `PROGRESS.md` + `NEXT_SESSION.md`, and give the handoff block from `PROJECT.md` §15.

## Product in one paragraph

Gopher Capital is a local-first, autonomous **simulated** stock-trading research system: $1,000 virtual capital, 30 calendar days, Alpaca market data, local AI via Ollama as an advisor only, a native Go simulated broker, SQLite for all state, and a React dashboard. Real money only through the locked live broker that Jason arms himself (D-057). Full requirements: `PROJECT.md`.

## Hard rules (never violate)

- **No live trading without Jason.** `LIVE_TRADING_ENABLED` defaults to false and nothing (config migration, model output, restart, autopilot) may turn it on. The locked live broker exists (DECISIONS.md D-057): it needs `TRADING_MODE=live` + `LIVE_TRADING_ENABLED=true`, Keychain live keys, arming by Jason (`make arm-live` + typed phrase), a capital cap, and is dry-run by default. Never enable, arm, raise the cap or turn off dry run on Jason's behalf. The same holds for the second lock, monthly investing (D-077): `AUTOINVEST_MODE` defaults to off, `AUTOINVEST_DRY_RUN` to true, and only Jason sets live, arms it or raises its amount or limit.
- **Alpaca market-data client is read-only** (GET only, paper host for calendar/assets). Order placement belongs behind the future `Broker` interface and risk engine, never in `internal/market`.
- **AI is advisory only.** AI cannot submit orders, change risk limits, change balances, see credentials, or override deterministic strategy/risk decisions. Validate every model response; invalid or missing output fails safe (no trade).
- **No cloud AI.** No paid or hosted LLM dependencies.
- **Secrets** only in env vars / `.env` (gitignored). Never commit keys. Never send credentials to the frontend or the AI.
- **Bind to 127.0.0.1** by default. State-changing API calls (anything not GET/HEAD/OPTIONS) require `Authorization: Bearer $API_TOKEN`. If `API_TOKEN` is empty, state-changing calls are refused (fail closed).
- **No microservices.** One Go modular monolith.
- Never duplicate orders after an uncertain operation; simulation state must survive restarts.

## Stack

| Area | Choice |
|---|---|
| Backend | Go (see `backend/go.mod`), stdlib `net/http` router, `log/slog` JSON logs |
| DB | SQLite via pure-Go `modernc.org/sqlite` (no cgo), WAL mode, foreign keys on |
| Migrations | `golang-migrate` with embedded SQL files in `backend/internal/storage/migrations` |
| Queries | sqlc (introduced when real query volume arrives; see DECISIONS.md) |
| Frontend | React + TypeScript + Vite, Tailwind CSS, shadcn/ui on a neutral grayscale base with subtle colour (D-074), pnpm. Lightweight Charts arrives in Phase 6 |
| AI | Ollama running natively on macOS (not in Docker) |
| Deploy | Docker Compose for backend + frontend only |
| Tests | `go test`, Vitest, Playwright (Playwright from Phase 6) |

## Layout

```
backend/   Go module (cmd/server, internal/{app,config,logging,storage,api,...})
frontend/  React + TS (Vite)
docs/      OpenAPI spec and design notes
scripts/   helper scripts
data/      local SQLite files (gitignored)
```

Package plan for later phases (create only when a phase needs it): `domain, market, strategy, indicators, ai, risk, broker, simulation, execution, portfolio, backtest, scheduler`, plus `cmd/worker`.

## Coding conventions

- Go: small packages with interfaces at the consumer side; `context.Context` first arg for I/O; errors wrapped with `%w`; no global state except `main`. `gofmt` + `go vet` clean.
- Money: never `float64` for cash/prices in accounting code (use integer cents or a decimal type; decide in Phase 5 and record it).
- Timestamps: UTC, RFC 3339 in SQLite TEXT columns.
- Every migration is a numbered up/down pair; never edit a migration that has been committed — add a new one.
- API: JSON, prefix `/api/v1`, errors as `{"error": "..."}`. Keep `docs/openapi.yaml` in sync with handlers.
- TypeScript: strict mode, no `any` without a comment.
- Small, independently testable tasks; targeted tests before broad suites.

## Commands

See `README.md` → Development. Short version: `make test`, `make run-backend`, `make run-frontend`, `docker compose up --build`.
