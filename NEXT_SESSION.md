# NEXT_SESSION

**Phase:** 2 — Market Data, in progress. Phase 1 complete (branch pushed, no PR, per Jason).
**Done in Phase 2:** migration 000002, `internal/market` (types, calendar, validation, service), `internal/market/alpaca` (read-only client), sqlc + `storage.MarketStore`. See PROGRESS.md.
**Also done:** config + app wiring + background poller, market API endpoints, `make market-check`.
**Next exact task:** 2.8 — shadcn/ui (neutral monochrome theme, per Jason, D-019) in `frontend/`; restyle status page; add a market status panel from GET /api/v1/market/status; Vitest tests.
**Then:** Jason runs `make market-check` on his Mac → fix anything it reveals → mark Phase 2 done → ask Jason before pushing.
**Jason's long-term goal (D-018):** autonomous real-money trading after the simulation. Do NOT build it now; keep the market client read-only and plan a separate `Broker` interface in Phase 5.
**Jason's Alpaca paper keys are in `.env` on his Mac only.** Never ask for them in chat; test with fixtures here.
**Watch out for:**
- Alpaca bars default to feed=sip, which the free plan rejects: always send feed=iex.
- IEX bars are often missing for quiet minutes; gaps are warnings, not errors.
- sqlc is installed with `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` (needs cgo); generated code is committed so it's only needed to regenerate.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
