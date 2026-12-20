# NEXT_SESSION

**Phase:** 3 — Strategy and Scanner (starting). Phases 1–2 complete; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 3.1 — `backend/internal/indicators`: EMA, RSI(14 Wilder), session VWAP, ATR(14 Wilder), relative volume (same time-of-day vs prior N sessions), momentum (ROC). Pure functions on []market.Bar with table tests.
**Then:** 3.2 migration 000003 (strategies, strategy_parameters, signals) + sqlc → 3.3 momentum strategy (deterministic, configurable params, explainable reasons) → 3.4 scanner over MARKET_SYMBOLS using stored bars, signal history persisted → 3.5 API GET /scanner, /signals, /strategies + dashboard Scanner card → push.
**Waiting on Jason:** run `make market-check` on his Mac (keys only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; keep market client read-only, design a `Broker` interface in Phase 5.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (needs `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`). Generated code is committed.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; after adding, keep colours grayscale (replace any `text-white` on destructive with `text-destructive-foreground`).
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
