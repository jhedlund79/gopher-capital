# NEXT_SESSION

**Phase:** 7 — Backtesting. Backend done (internal/backtest, storage backtest_runs, API /api/v1/backtests, `make backtest`). Phases 1–6 complete; branch `claude/project-thread-u7m99b` pushed, no PR (ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 7.5 — frontend Backtesting page (route /backtest): form (symbols, from/to, "Download missing history" when can_fetch), job progress polling GET /backtests `current`, runs table, selected run: KPI metrics, equity curve, trades table, assumptions + warnings. Add mock to e2e/mockApi.ts, Vitest + screenshot check.
**Then:** D-027 (backtest assumptions) in DECISIONS.md, ROADMAP Phase 7 ✅, push. Then Phase 8 prep.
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
