# NEXT_SESSION

**Phase:** 8 — 30-day simulation run (next). Phases 1–7 complete; branch `claude/project-thread-u7m99b` pushed, no PR (ask before PRs/merges to main, real-money trading, or deleting data).
**Full-product build (D-033–D-042, done):** see PROGRESS.md top. Migrations now go to 000015 (000009/000012/000016 unused). Autopilot (internal/autopilot + internal/tuner) and the AI strategy lab (internal/rules, internal/lab) are wired together in internal/app/labpilot.go. Paper broker stays off unless TRADING_MODE=paper and PAPER_BROKER_ENABLED=true.
**Production must-haves (Jason 2026-12-20: "Do all must have and resume development when limits hit until done"):** progress list at the top of PROGRESS.md. Build the next unchecked PR-n item there, commit + push to u7m99b after each. Live trading stays off (must-have 12 needs his separate go-ahead). Readiness doc: https://claude.ai/artifact/X5pa5QZDpFCs4xVctdwC2u
**Next exact task (after the must-haves):** Phase 8 prep per ROADMAP.md (read the Phase 8 row first). The real run needs Jason's Mac (server kept running, Ollama up, market polling on). Ask him before starting the 30-day session.
**Fractional shares (D-028):** qty is `money.Shares` (micro-shares). Always use money.ValueUp/ValueDown/SharesFor/Prorate for price × qty; never `Cents(qty) * price`.
**AI Elements (D-030, done):** Local AI page shows each analysis as a Trace (prompt → reply → validation → reasoning → gate). Reuse `components/ai/AnalysisTrace.tsx` for any AI reasoning UI.
**App icon (D-032, done):** components/AppLogo.tsx + scripts/gen-icons.py. Branch was fast-forwarded to the feature thread's head (42f1cf0) first.
**Feeds (D-031, done):** backtests/history use ALPACA_HISTORY_FEED=sip (ends 16 min before now; IEX fallback with a note if refused). Live feed is ALPACA_DATA_FEED (iex|sip, restart to apply). Jason should run `make env-sync` then `make market-check` to confirm SIP history works on his keys.
**Backtesting (done):** dashboard #/backtest or `make backtest FROM= TO= SYMBOLS= FETCH=1`. Results in table backtest_runs. AI not replayed (D-027). A 20-session, 2-symbol run takes ~4.5 s here (scanner re-evaluates history every bar; optimise if long runs feel slow).
**Waiting on Jason:** nothing for Phases 6–7. Both real checks passed on his iMac 2026-12-20 (Alpaca market data; Ollama `qwen3.8:27b`, AI_MODE=gate). Phase 8 (30-day run) will need him to keep the server running on his Mac.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; the Broker interface must let a paper/live broker slot in later behind the risk engine.
**Watch out for:**
- UI must look professional (Jason). Check visuals with `SCREENS=/tmp/s pnpm e2e e2e/screens.spec.ts` and read the PNGs before pushing UI work.
- Alpaca bars default to feed=sip; we always send an explicit feed (live: ALPACA_DATA_FEED, history: ALPACA_HISTORY_FEED). IEX gaps are warnings.
- sqlc: `make sqlc` (~/go/bin/sqlc v1.31.1). Use `CAST(sqlc.arg(x) AS TEXT)` to avoid interface{} params. Generated code is committed.
- Locally Go is 1.24: run with `GOTOOLCHAIN=go1.27.5`.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; keep colours grayscale (destructive uses `text-destructive-foreground`).
- AI gate fails safe: no/invalid AI output blocks entries, never exits.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
