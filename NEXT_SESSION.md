# NEXT_SESSION

**Phase:** 7 — Backtesting (starting). Phases 1–6 complete; branch `claude/project-thread-u7m99b` pushed, no PR (ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 7.1 — `internal/backtest`: replay stored (or fetched) historical 5-minute bars through the same strategy, risk engine and simulated broker with a simulated clock and bar-derived quotes (ask = close + half assumed spread); no AI by default (option to replay recorded analyses). Deterministic, reproducible (record params hash, data range, execution assumptions).
**Then:** 7.2 metrics (net P&L, win rate, profit factor, max drawdown, expectancy, exposure, per-exit-reason breakdown) → 7.3 tables backtest_runs/backtest_trades + API POST /backtest (token) and GET /backtest/{id} → 7.4 `make backtest` CLI → 7.5 dashboard Backtesting page with equity curve and trades → push.
**Waiting on Jason:** nothing for Phases 6–7. Both real checks passed on his iMac 2026-12-20 (Alpaca market data; Ollama `qwen3.8:27b`, AI_MODE=gate). Phase 8 (30-day run) will need him to keep the server running on his Mac.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; the Broker interface must let a paper/live broker slot in later behind the risk engine.
**Watch out for:**
- UI must look professional (Jason). Check visuals with `SCREENS=/tmp/s pnpm e2e e2e/screens.spec.ts` and read the PNGs before pushing UI work.
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (~/go/bin/sqlc v1.31.1). Use `CAST(sqlc.arg(x) AS TEXT)` to avoid interface{} params. Generated code is committed.
- Locally Go is 1.24: run with `GOTOOLCHAIN=go1.27.5`.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; keep colours grayscale (destructive uses `text-destructive-foreground`).
- AI gate fails safe: no/invalid AI output blocks entries, never exits.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
