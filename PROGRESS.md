# PROGRESS

_Last updated: 2026-12-20_

## Current phase
Phase 1 — Foundation: **complete, awaiting Jason's review** (pushed to GitHub branch `claude/project-thread-u7m99b`; no PR yet, per Jason).

## Completed
- 1.1 Handoff docs: CLAUDE.md, PROJECT.md (plan v1.1 verbatim), ROADMAP.md, PROGRESS.md, DECISIONS.md, NEXT_SESSION.md.
- 1.2 Go module (Go 1.27), `internal/config` (env + .env, validation, live trading rejected), `internal/logging` (slog JSON).
- 1.3 `internal/storage`: modernc SQLite (WAL, foreign keys, busy timeout), embedded golang-migrate migrations, migration 000001 (application_settings, audit_events, simulation_sessions), audit helper.
- 1.4 `internal/api`: GET /api/v1/health (503 when DB down/dirty), bearer-token guard on state-changing requests (denials audited), security headers, request logging; `internal/app` wiring + graceful shutdown; `cmd/server`; `docs/openapi.yaml`; `.env.example`.
- 1.5 `frontend/`: Vite + React 19 + TypeScript (strict) + Tailwind v4, pnpm; status page polling `/api/v1/health` through the Vite proxy; Vitest + Testing Library tests; oxlint.
- 1.6 `docker-compose.yml` (backend + frontend/nginx, 127.0.0.1 ports, named volume, Ollama via host.docker.internal), Dockerfiles, Makefile, README dev instructions.
- 1.7 Verification (see below).

## In progress
Nothing.

## Remaining
Phase 1: only Jason's confirmation of defaults D-001…D-005 and merging the branch into main when Jason is ready.
Phases 2–9: see ROADMAP.md.

## Known bugs / limitations
- No Playwright yet (planned for Phase 6 when there are real pages).
- sqlc not wired yet (D-008, Phase 2).

## Decisions made
DECISIONS.md D-001 … D-013. D-001 to D-005 are defaults awaiting Jason's confirmation.

## Files created or modified
CLAUDE.md, PROJECT.md, ROADMAP.md, PROGRESS.md, DECISIONS.md, NEXT_SESSION.md, README.md, Makefile, docker-compose.yml, .gitignore, .env.example, docs/openapi.yaml, backend/** , frontend/** , scripts/.gitkeep

## Latest test results (2026-12-20)
- `make test`: go vet clean; go test pass (api, app, config, logging, storage); tsc typecheck clean; Vitest 3/3 pass.
- `make lint`: gofmt clean, oxlint clean.
- Native run: backend on 127.0.0.1:8080 creates ./data/microtrader.db, migrates to v1, health 200; unauthenticated POST → 401 and audit row; Vite dev server on :5173 renders "Healthy / Connected (schema v1) / Live trading Disabled".
- Docker Compose: both images build, backend container healthy, dashboard on 127.0.0.1:3000, `/api` proxied through nginx, token guard works.

## Exact next task
Phase 2.1: add sqlc (config + queries for existing tables), then create the `internal/market` package with a `MarketDataProvider` interface and an Alpaca client that fetches 5-minute bars for one symbol (IEX feed), with tests using a recorded HTTP fixture. Needs Jason's Alpaca API keys in `.env` for a live check.
