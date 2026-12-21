# NEXT_SESSION

**Phase:** 8 — 30-day paper run IN PROGRESS on Jason's MacBook Pro (session `sim_ac97e0f218393b43`, ends 2027-01-19). Do not start or stop a session without asking him. Phases 1–7 complete; branch `claude/project-thread-u7m99b` pushed, no PR (ask before PRs/merges to main, real-money trading, or deleting data).
**Full-product build (D-033–D-042, done):** see PROGRESS.md top. Migrations now go to 000015 (000009/000012/000016 unused). Autopilot (internal/autopilot + internal/tuner) and the AI strategy lab (internal/rules, internal/lab) are wired together in internal/app/labpilot.go. Paper broker stays off unless TRADING_MODE=paper and PAPER_BROKER_ENABLED=true.
**Production must-haves (D-043–D-049, done 2026-12-21):** heartbeat + phone kill switch + Mac self-check, account loss limits + order-rate breaker, safe upgrades (`make upgrade`/`rollback`, pre-migration backups), broker-held stops (BROKER_PROTECTIVE_STOPS), fill/cash reconciliation, continuous sessions, autopilot real-money rules, fill calibration (SIM_SLIPPAGE_AUTO), ACCOUNT_TYPE=cash + SIP readiness item, and dashboard cards for all of it. Operator guide: docs/runbook.md. Migrations now go to 000017. Must-have 12 (live broker) is NOT built. Jason chose a paper soak first (D-050): weeks on Alpaca paper, then he decides. Readiness doc: https://claude.ai/artifact/X5pa5QZDpFCs4xVctdwC2u
**Nice-to-haves (D-051–D-056, done 2026-12-21):** offsite backups + restore drills, log rotation + API/Ollama health, split gate + halt alerts, trade_updates stream, chaos tests, tax.csv, optional API_READ_AUTH.
**Coding models (Jason 2026-12-21):** prefer Ollama/local models for coding; hosted model only when Ollama is unreachable or not good enough (say so), and review/test local output. Cloud sessions can't reach his Ollama.
**Daily routine (D-058):** scheduled task `microtrader-daily-bug-check` runs weekdays after the close.
**Next exact task:** install the signal-status fix with `make upgrade` after the 2026-12-21 close and confirm new signals leave status "new". Then: after the first market session (2026-12-21, 14:30–21:00 UTC), check `make sim-status`, `make agents-status`, the Activity log and `/api/v1/safeguards` for reconciliation halts, order errors and protective stops, and record the result in PROGRESS.md. What to watch: D-050. Upgrade only after the close (`make upgrade`).
**Fractional shares (D-028):** qty is `money.Shares` (micro-shares). Always use money.ValueUp/ValueDown/SharesFor/Prorate for price × qty; never `Cents(qty) * price`.
**AI Elements (D-030, done):** Local AI page shows each analysis as a Trace (prompt → reply → validation → reasoning → gate). Reuse `components/ai/AnalysisTrace.tsx` for any AI reasoning UI.
**App icon (D-032, done):** components/AppLogo.tsx + scripts/gen-icons.py. Branch was fast-forwarded to the feature thread's head (42f1cf0) first.
**Feeds (D-031, done):** backtests/history use ALPACA_HISTORY_FEED=sip (ends 16 min before now; IEX fallback with a note if refused). Live feed is ALPACA_DATA_FEED (iex|sip, restart to apply). Jason should run `make env-sync` then `make market-check` to confirm SIP history works on his keys.
**Backtesting (done):** dashboard #/backtest or `make backtest FROM= TO= SYMBOLS= FETCH=1`. Results in table backtest_runs. AI not replayed (D-027). A 20-session, 2-symbol run takes ~4.5 s here (scanner re-evaluates history every bar; optimise if long runs feel slow).
**Waiting on Jason:** `make mac-setup APPLY=1` (sudo: restart after power failure, Power Nap off), turning off automatic macOS updates, and optional HEARTBEAT_URL / ALERTS_NTFY_TOPIC / REMOTE_KILL_* in `.env`.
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
