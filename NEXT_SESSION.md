# NEXT_SESSION

**Phase:** 5 — Risk and Simulation Engine (starting). Phases 1–4 complete in code; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 5.1 — decide money type (integer cents, record as D-023); migration 000005 (accounts, orders, fills, positions, daily_risk_state); `internal/broker`: `Broker` interface (SubmitOrder with client_order_id idempotency, CancelOrder, Orders, Positions, Account) + simulated broker (market/limit fills at bid/ask + slippage, spread, partial fill none for v1).
**Then:** 5.2 `internal/risk` (max 2 positions, $500 exposure, $3–5 risk/trade, $10 daily loss shutdown, 3 trades/day, no shorting, no trading when data stale or calendar unknown) → 5.3 execution loop: signal → AI gate (`Analyzer.EntryVerdict`) → risk → broker; exits on stop/target/strategy exit/before close → 5.4 restart recovery (no duplicate orders) → 5.5 simulation session + scheduler, API + dashboard cards → push.
**Waiting on Jason:** `make market-check` and `make ai-check` on his Mac (keys and Ollama only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; the Broker interface must let a paper/live broker slot in later behind the risk engine.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (~/go/bin/sqlc v1.31.1). Use `CAST(sqlc.arg(x) AS TEXT)` to avoid interface{} params. Generated code is committed.
- Locally Go is 1.24: run with `GOTOOLCHAIN=go1.27.5`.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; keep colours grayscale (destructive uses `text-destructive-foreground`).
- AI gate fails safe: no/invalid AI output blocks entries, never exits.
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.
