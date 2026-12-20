# NEXT_SESSION

**Phase:** 2 — Market Data, in progress. Phase 1 complete (branch pushed, no PR, per Jason).
**Done in Phase 2:** migration 000002, `internal/market` (types, calendar, validation, service), `internal/market/alpaca` (read-only client), sqlc + `storage.MarketStore`. See PROGRESS.md.
**Next exact task:** 2.5 — config (ALPACA_* URLs, MARKET_SYMBOLS) + wiring in app.
**Then:** 2.6 GET /api/v1/market/status, /market/bars (+ POST /market/sync, token) → 2.7 `cmd/marketcheck` + `make market-check` for Jason to verify against real Alpaca → docs/openapi → push only after asking Jason.
**Jason's Alpaca paper keys are in `.env` on his Mac only.** Never ask for them in chat; test with fixtures here.
**Watch out for:**
- Alpaca bars default to feed=sip, which the free plan rejects: always send feed=iex.
- IEX bars are often missing for quiet minutes; gaps are warnings, not errors.
- sqlc is installed with `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` (needs cgo); generated code is committed so it's only needed to regenerate.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
