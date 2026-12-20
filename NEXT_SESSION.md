# NEXT_SESSION

**Phase:** 6 — Dashboard (starting). Phases 1–5 complete in code; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 6.1 — split the single dashboard into pages (Overview, Simulation, Scanner, Positions, Orders & Trades, AI, Settings) with a simple client router and a shadcn sidebar/nav; keep monochrome. Add equity curve from GET /portfolio snapshots with Lightweight Charts (grayscale).
**Then:** 6.2 Orders/trades/fills tables with filters → 6.3 per-symbol candlestick chart with signals and fills (needs a GET /market/bars consumer) → 6.4 control buttons (start/pause/resume/emergency stop) that ask for the API token and keep it only in sessionStorage → 6.5 Playwright smoke test → push. Then Phase 7 backtesting.
**Waiting on Jason:** allow the Remote Control card so Claude can pull the Ollama model (qwen 27B) on his iMac and run `make ai-check`. Also `make ai-check` on his Mac (`make market-check` passed 2026-12-20) (keys and Ollama only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; the Broker interface must let a paper/live broker slot in later behind the risk engine.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (~/go/bin/sqlc v1.31.1). Use `CAST(sqlc.arg(x) AS TEXT)` to avoid interface{} params. Generated code is committed.
- Locally Go is 1.24: run with `GOTOOLCHAIN=go1.27.5`.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; keep colours grayscale (destructive uses `text-destructive-foreground`).
- AI gate fails safe: no/invalid AI output blocks entries, never exits.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
