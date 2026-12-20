# NEXT_SESSION

**Phase:** 5 — Risk and Simulation Engine (starting). Phases 1–4 complete in code; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 5.3 — `internal/simulation/engine.go`: Engine (Start/Load/Pause/Resume/EmergencyStop/Stop, HandleSignal(sig, ai.Verdict) → risk.CheckEntry → sim broker with client id `entry|<signal uid>`, Tick: broker.Process, cancel stale entry orders, exits for stop (bid or bar low ≤ stop, WorstPrice=stop) / target (bid ≥ target) / end_of_day (≤10 min to close) / overnight_carry, daily loss halt → flatten, snapshots every 5 min, session end at ends_at). Pricer: stored quote, else bar-close fallback (exits only, Source=bar_fallback). Restart recovery: replay fills to reconcile cash/positions, cancel stale entry orders.
**Then:** 5.4 config (SIM_*, RISK_* env vars) + app wiring (scanner OnNewSignal → AI verdict → engine; poller onSync → scanner then engine.Tick) → 5.5 API /simulation, /account, /portfolio, /positions, /orders, /trades, /risk + OpenAPI + dashboard simulation card → D-023 (cents), D-024 (risk min informational), D-025 (execution model), D-026 (daily-loss flatten policy) → push.
**Waiting on Jason:** allow the Remote Control card so Claude can pull the Ollama model (qwen 27B) on his iMac and run `make ai-check`. Also `make market-check` and `make ai-check` on his Mac (keys and Ollama only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; the Broker interface must let a paper/live broker slot in later behind the risk engine.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (~/go/bin/sqlc v1.31.1). Use `CAST(sqlc.arg(x) AS TEXT)` to avoid interface{} params. Generated code is committed.
- Locally Go is 1.24: run with `GOTOOLCHAIN=go1.27.5`.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; keep colours grayscale (destructive uses `text-destructive-foreground`).
- AI gate fails safe: no/invalid AI output blocks entries, never exits.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
