# NEXT_SESSION

**Phase:** 1 complete (awaiting Jason's review); Phase 2 not started.
**State:** pushed to branch `claude/project-thread-u7m99b` (no PR yet, Jason chose branch only). Backend + frontend + Docker Compose all run and tests pass. See PROGRESS.md for verification details.
**Next exact task:** Phase 2.1 — wire sqlc for existing tables, then `internal/market` with a `MarketDataProvider` interface and an Alpaca 5-minute-bar client (IEX feed) tested against a recorded fixture.
**Before starting Phase 2:** confirm Jason has answered D-001…D-005 in DECISIONS.md; ask for Alpaca keys (go in `.env`, never committed); verify current Alpaca data API docs and free-tier limits by web search.
**Watch out for:**
- Run the server from the repo root (`make run-backend`) so `.env` and `./data/` resolve there.
- Docker uses the `microtrader-data` volume, not `./data/`.
- Node 26 has no Corepack; install pnpm with npm.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
