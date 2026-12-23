# PROGRESS

_Last updated: 2026-12-23_

## Documentation checkpoint
- **Completed:** added a level-1 Mermaid architecture diagram to `README.md` showing the dashboard, Go modular monolith, SQLite, Alpaca read-only market data, Ollama, brokers, alerts, and major dependencies.
- **Test results:** documentation-only change; no code tests required. Mermaid structure and rendered preview still need review.
- **Files changed:** `README.md`.
- **Next task:** review the diagram rendering, open a PR, and run tribunal review.

## Current phase
**Backtest without trading costs (2026-12-23, branch `claude/project-thread-ey01rq`, from main):** built, D-079, no migration: `make backtest NOCOSTS=1`, `internal/backtest/edge.go`, `NoCosts` in `internal/broker/sim` and `internal/backtest`, a refusal in `simulation.NewEngine`. Checks: go vet and go test ./... pass; a run with costs has the same fingerprint and result as on main. Tribunal on aa581db: nothing to fix. Real 2026 prices: -24.87% with costs, +1.23% without, not distinguishable from luck (D-079). Next: Jason decides whether to retire the strategy; no PR yet.
**Daily summary on the phone (2026-12-22, branch `claude/project-thread-6sj29x`, from main):** built, D-076, no migration: `internal/app/summary.go`, `internal/reports/summary.go`, `internal/card`, pictures in `internal/alerts`, one line of text in Settings. New dependency `golang.org/x/image`. Checks: go vet and go test ./... pass; tsc, lint, Vitest 100/100; card looked at (`docs/screenshots/daily-summary-card.png`). Not yet sent through the real ntfy.sh. Tribunal on 09ed6f8 (PR 22): no P0 or P1, one P2 (retry after a lost answer sent the picture again and again) and three P3 (a run ended the same day was missing, letters the font lacks, very wide percentages); all four fixed, with tests, and confirmed on 2c75359. The re-check's one P3 (an outage of a few hours lost the day's phone summary) is fixed too. Next: merge, then `make upgrade` on Jason's Mac (his yes 2026-12-22).
**Reconciliation after a restart of the runs (2026-12-22, branch `claude/project-thread-dbarbe`, from main):** fixed, D-075, no migration: `internal/safeguards/fills.go`, `internal/storage/sim.go` (`EndedOrders`), `internal/app/safeguards.go`. Tests for known fills of an ended run, six kinds of unknown or different fills that must still halt, a leftover position, a failed read and the window edges; the new tests fail without the fix. On a copy of the real database the query returns exactly the stopped run's 12 orders. go vet, go test ./... and `go test -race` on the changed packages pass. Tribunal on e4681bc: no P0 to P2; one P3, left as is: a trade the app really does not know now blocks for up to four days instead of three. PR 21, merged 2026-12-22 (ebfc848) and installed on Jason's Mac the same day, on his yes. Halt cleared there, then two full comparisons with the real Alpaca paper account were clean, cash difference 0.
**Install on Jason's Mac (2026-12-22, 21:11 UTC, on his yes):** main at bfec598 with `make upgrade`. Name move done, `data/rename-unfinished` gone, row counts unchanged apart from new audit events and prices, all three runs intact, restore drill ok, live trading off. The preview of the redesign on port 8090 was removed.
**Tribunal reviews (2026-12-22, on Jason's Mac, review only):** c26e1aa: 11 sandbox cases with fake services, no findings; a server running outside the service was not tested. 28a9ea9: no P0 to P2, four P3 (see NEXT_SESSION.md); real-money lock, arming, limits and kill switch unchanged by reading, and main's own LiveTradingCard and LiveBuyCard tests pass on it; tsc, Vitest 100/100, Playwright 54 passed and 67 skipped. No live account was used. PR 17 was installed later that day.
**Paper runs started again (2026-12-22, Jason's Mac, no code change):** folder renamed to `gopher-capital`, service reinstalled from it, database backed up and checked first (`microtrader-20261222-201342.db`). Old 30-day run ended flat at $994.64; the first "S&P 500" and "ARKK" portfolios deleted. New: `sim_a7958ed305cff586`, "S&P 500" (SPY at $726.95) and "ARKK" (ARKK at $75.24), $1,000 each, all ending 2027-01-21. Health ok, paper mode, live trading off. Correction: reconciliation was first reported clean, but it halted at 20:15 UTC, 1.5 minutes after the restart (D-075). Tribunal on the old-name cleanup (f64cd1f): no P0/P1, two P2 (see NEXT_SESSION.md); go vet, go test ./..., tsc and Vitest 97/97 pass there.
**Dashboard redesign (2026-12-22, branch `claude/project-thread-1nk27q`, main merged in):** built, D-074. Every page reviewed; duplicate sections removed, long pages split into tabs, new Real money page, subtle colour. Frontend changes, plus wording in backend messages that name dashboard places. Checks 2026-12-22: typecheck, lint, build, Vitest, Playwright (light, dark, phone width) and go test pass. Also added `favicon.ico` (gopher, from `scripts/gen-icons.py`) for browsers that ignore the icon links; smoke test covers it. PR 18, merged 2026-12-22 on Jason's yes. Tribunal on 28a9ea9: no P0 to P2; its four P3s are fixed (bell link opens Alerts, error shown when the arming checklist cannot load, day cards show the starting equity, token box above the tabs). Vitest 100/100, Playwright 59/59 with PWA=1. Installed on Jason's Mac 2026-12-22.
**Buy recommendations (2026-12-22, branch `claude/project-thread-rutggb`, from main):** built, D-071: `internal/longterm/recommend.go`, changes in `service.go` and `portfolio.go`, migration 000027, `RecommendationsCard.tsx`, `#/portfolios?buy=`. Checks 2026-12-22: go vet and go test ./... pass, `go test -race ./internal/longterm` passes; tsc, lint, Vitest, Playwright research tests pass; screenshots looked at. Built-in code review: 10 problems found, all fixed. Tribunal (2026-12-22, on 047d330): no serious problems, 2 smaller ones settled (failed test retried after an hour; a stock without its own record can be Buy, now written in D-071). Passed its test on real prices; news part not run with Ollama yet. PR 13, merged into main on Jason's yes (2026-12-22); not installed yet.
**Buy now (2026-12-22, branch `claude/project-thread-51sfvy`, from main):** built, D-072, no migration. Paper: `internal/invest/now.go`, `POST /portfolios/{id}/orders/now`, `now` on create and order, page `#/portfolios`. Live: `internal/simulation/manual.go`, `internal/risk/manual.go`, `app.BuyLive/SellLive`, `components/LiveBuyCard.tsx` on `#/trading`; locked until Jason switches to live. Not yet run on real Alpaca quotes. Checks 2026-12-22: go vet and go test ./... pass; tsc, lint, build, Vitest 93/93, Playwright pass; screenshots looked at. Tribunal on 2f78f5b: no P0 or P1, its P2 and P3 notes handled. Then, on Jason's ask (2026-12-22), stocks bought by hand were kept apart from the strategy: own money and results (`Engine.value`), own real-money limit, and loss limits that look at and sell only the strategy (`Engine.StopStrategy`). The two limits, $1,000 each, are on the Real money page (`live.limits`, `PUT /live/limits`) and replace `LIVE_MAX_CAPITAL`. go vet, go test ./..., tsc, Vitest and Playwright pass; tribunal reviewed up to 8e07372: no P0 or P1, two follow-ups (P2, P3) in D-072. PR 14 merged into main 2026-12-22 (3f61c52); not installed yet.
**README (2026-12-22, branch `claude/project-thread-ehrz7f`, from main):** now describes Gopher Capital, its features, the December 2026 additions, results so far and safety; dashboard screenshot in dark mode (`docs/screenshots/overview-dark.png`, Jason asked); stale Ollama, `TRADING_MODE` and `LIVE_TRADING_ENABLED` rows corrected. Text only, no tests run. Text edited with the Humanizer plugin's instructions, as Jason asked. Tribunal review on his MacBook found four inaccurate sentences, all fixed. PR 12, merged 2026-12-22 on Jason's yes. Follow-up on the same branch adds buy recommendations (D-071) and Buy now (D-072), PR 15, merged 2026-12-22. After the redesign (D-074) the page names and the dark screenshot were updated in a new PR; merge only on Jason's yes.
**Paper portfolios (2026-12-22, branch `claude/project-thread-65s02f`, from main):** built, D-070: `internal/invest`, `internal/api/invest.go`, `internal/app/invest.go`, `internal/storage/invest.go`, migration 000026, page `#/portfolios`, OpenAPI. Checks 2026-12-22: go vet and go test ./... pass; tsc, lint, build, Vitest 89/89, Playwright research 5/5, screenshots looked at. Code review round 1: 6 problems fixed (waiting orders, cancelling, halted stocks, reused IDs); round 2: 2 fixed (halted order could not be cancelled, a stock missing from one download was sold); round 3: 4 fixed (halted holdings at a rebalance, gaps after time off, a cancelled order no longer ends the return to the mix); round 4: 3 fixed (stocks left out of a download); round 5: 3 fixed (calendar loaded first, orders after a run's last close, unreadable portfolios no longer stop the app); round 6: 1 fixed (old error after deleting). Checks after round 5: go test ./..., Vitest 89/89, Playwright 50 passed, 37 skipped by design. Fixed-length runs (30/90/365 days) added for Jason's S&P 500 and ARKK runs. Daily strategy page: new paper rule "Hold the S&P 500" (Jason's ask). Not yet run on real Alpaca data. PR 10 is open; merge only on Jason's yes.
**Daily strategies, monthly report, company stock tracker (2026-12-21, branch `claude/project-thread-65s02f`, from main; Jason: "Yes all three please"):** built, with dashboard pages. D-067 to D-069. PR 9 merged into main 2026-12-22 (5e6f46e) on Jason's yes; not installed on his Mac yet.
- 1 `internal/daily`, page `#/daily`, `make daily-backtest`. Run on real prices on Jason's Mac 2026-12-21: no daily rule beat SPY, and the current intraday strategy lost 24.9% over 2026 (numbers in D-067). A temporary copy of the database was used; nothing on the Mac was changed.
- 2 `internal/reports/monthly.go`, `internal/app/monthly.go`, Reports → Monthly. Reaches the phone only once an ntfy topic is set.
- 3 `internal/rsu`, page `#/rsu`, CSV/XLSX import with preview. Not yet tried with a real Morgan Stanley file.
- Migrations 000020 to 000025. Code review round 1 found 12 problems (import matching, evening decisions, monthly retry), all fixed. Round 2 found 9 (import edge cases, split warning, forms kept through a failed refresh), rounds 3 to 24 found 11, 8, 9, 6, 4, 2, 1, 3, 4, 3, 1, 2, 1, 4, 2, 7, 1, 5, 1, 2, 2 and 3 smaller ones; all fixed. Checks 2026-12-22: go vet and go test ./... pass; tsc, lint, vite build, Vitest 86/86, Playwright 83 passed (screenshots included), 1 skipped by design.
- Written with the hosted model: Jason's Ollama is not reachable from a cloud thread.
**Five profit and safety features (2026-12-21, branch `claude/project-thread-f5ubw5`, from main; Jason: "start on the other features ... until done"):** 1 profit check, 2 paper portfolio of long-term picks, 3 smarter exits, 4 more realistic backtests, 5 similar-stock limit. No PR yet; not installed on Jason's Mac.
- 1 done: profit check (D-061): `internal/reports/profit.go`, readiness item `profit_check`, `GET /performance/profit-check`, `MARKET_DATA_MONTHLY_COST`, Performance page card. go test, tsc, lint, Vitest pass; screenshot checked.
- 2 done: long-term paper portfolio (D-062): `internal/longterm/portfolio.go`, migration 000019, start/stop API, card on the Long-term picks page. Tests as above. Jason starts it with the button.
- 3 and 5 done: rising stop (D-063) and similar-stock limit (D-064), both off by default: `internal/simulation/protect.go`, settings section `protection`, Settings card, Compare variants `rising_stop` / `limit_similar`. Also fixed `riskState` counting a pending buy about a million times too large (it blocked other entries). Tests: simulation, settings, risk, app; Vitest 74/74; Playwright presets 3/3; screenshots checked.
- 4 done: realistic backtests (D-065): spread per stock, split-adjusted replays, 2 to 4 held-out periods in Compare. `backtest/spread.go`, `splits.go`, `compare.go`.
- Review of PR 8 (built-in code review, Jason asked): round 1 found 4 problems, round 2 found 7, round 3 found 4, round 4 found 2, round 5 found 3, round 6 found 3, round 7 found 2, round 8 found 2, round 9 found 2, round 10 found 4; all fixed in D-066. Round 11 found nothing important. Waiting for Jason's yes to merge.
- All five done. Final checks 2026-12-21: go vet and go test ./... pass; tsc, lint, vite build, Vitest 75/75, Playwright 45 passed / 31 skipped by design. Not yet run against real Alpaca data or Ollama. Next: Jason's yes to a PR into main, then `make upgrade` after a close.
**UI fix (2026-12-21):** Risk tolerance card no longer overlaps text in narrow columns (Risk & controls page): presets stack below a 42rem container, stats go 2×2 below 17rem (container queries in `RiskSwitch.tsx`). tsc, vitest 68/68, e2e risk-switch 5/5 pass; checked at 1100/1280/1440 px.
**Old name removed everywhere (2026-12-22, branch `claude/project-thread-wfewfh`, D-073):** repo renamed on GitHub by Jason; Go module, database, backups, launchd agents, logs, Docker volume, browser keys and docs now use `gopher-capital`. The move of an existing installation is `scripts/rename-move.sh`, called by `make upgrade`. Checks 2026-12-22: go vet, go test ./..., tsc, lint, build, Vitest 97/97 and Playwright 90/90 pass (PWA and screenshots included). The move was rehearsed with real old and new binaries and a stand-in for launchctl: run, backups, offsite folder, logs and `.env` carried over, a rerun after an interruption and `make rollback` work. Tribunal on f64cd1f: no P0 or P1, its two P2 and three P3 notes fixed. After the fixes: Vitest 98/98, Playwright smoke and PWA pass, and a move that failed twice and was rolled back was rehearsed. The real launchctl, Keychain and iCloud are not tested yet. PR 17 merged 2026-12-22 (ef6af20). Follow-up on the same branch: the two P3 notes in `scripts/upgrade.sh` and `scripts/rename-move.sh` (D-073), rehearsed with real old and new servers and a stand-in for launchctl; only shell scripts changed, so Go and frontend tests were not run again.
**App renamed to Gopher Capital (2026-12-22, branch `claude/project-thread-f3b9vr`):** displayed name only (dashboard, setup, alerts, installed-app name, README, API docs). Build, lint, Vitest 86/86, Playwright setup and screens 36/36, go test for alerts, app and cmd pass. README art added (Jason's image, `docs/images/gopher-trading-floor.jpeg`). App icon, tab icon and sidebar logo now use Jason's gopher picture (tab icon and logo transparent, no white box in dark mode). PR into main opened 2026-12-22; not installed. Next: Jason merges, then `make upgrade`.
**Phase 8 — 30-day paper run: in progress (set up 2026-12-20 on Jason's MacBook Pro).**
- Session `sim_ac97e0f218393b43`: $1,000 virtual capital, 30 days, started 2026-12-20, ends 2027-01-19 18:03 UTC. It was already active with no orders or trades, so it was kept and now routes to Alpaca paper. First market open: 2026-12-21 14:30 UTC (7:30 AM Phoenix).
- `.env`: TRADING_MODE=paper, PAPER_BROKER_ENABLED=true, BROKER_PROTECTIVE_STOPS=true, MARKET_SYNC_ENABLED=true. LIVE_TRADING_ENABLED=false.
- `make upgrade` (go vet + go test ./... passed, dashboard built), schema 15 to 17, pre-migration copy in data/backups. launchd agent `com.microtrader.server` is running under caffeinate.
- Checked: `make market-check` passed (SIP history allowed), `make ai-check` 3/3 valid, reconciliation clean against alpaca_paper, trade stream connected, kill switch off, system sleep already off on AC power.
- First session 2026-12-21, checked 15:52 UTC: paper orders fill and a protective stop rests at Alpaca; 3 entries, 2 closed (-$2.40), reconciliation clean.
- Bug fixed 2026-12-21 (drafted with local qwen3.8:27b, reviewed and adjusted): engine outcomes such as `order_submitted` broke the signals.status CHECK, so every signal stayed "new" and reports undercounted executed signals. `signalStatus` in internal/app/app.go maps them; test `signalstatus_test.go`. go vet, go test ./..., typecheck and Vitest pass. INSTALL PENDING: merge into main, then `make upgrade` from main after the close (the app has run from main since 2026-12-21 17:07 UTC). Signals recorded before the install keep status "new".
- Bug fixed 2026-12-21 (branch `claude/project-thread-rvxjq3`): the restore drill failed with "invalid uri authority: data" whenever BACKUP_DIR was relative (the default `data/backups`), because `VerifyBackup` built `file://data/...`. It now uses the absolute path; the backups themselves were not the problem. Test `TestVerifyBackupPaths` (fails without the fix). go vet and go test ./... pass. INSTALL PENDING: merge into main, then `make upgrade` after the close, then `make backup-drill` to refresh the result in Settings.
- Remaining for Jason: `make mac-setup APPLY=1` (needs the Mac password), automatic macOS updates off, and optional phone alerts and heartbeat.

**Long-term picks (D-058, 2026-12-21, branch `claude/project-thread-pmnqi8`):** Jason asked for the 10 best stocks for larger, long-term buys from history and news, chose price ranking + local-AI news, and wants his AXP employee stock ranked too. Built: `internal/longterm` (factors, ranking, AI news scorer with schema validation, monthly backtest vs SPY, background job service), `market.Service.AdjustedDaily` + `BarsRequest.Adjustment`, migration 000018 `longterm_state`, `/api/v1/longterm` (+ /config, /refresh, /backtest), OpenAPI, dashboard page `#/longterm` (top list with reasons and headlines, "Stocks you own", backtest KPIs/chart/years/caveats, full ranking, settings). Research only, never orders. Tests: go test ./... pass; tsc, lint, Vitest 22 files / 70 tests, Playwright for the page (light/dark) pass. Run against real Alpaca and Ollama on Jason's Mac 2026-12-21 in an isolated server (temp database, simulation mode): ranking with 21 news reads took 52 s with 0 AI errors, the 5-year backtest 6 s. Open: `MMC` in DefaultUniverse has less than a year of history and is left out.

**Production readiness (2026-12-20, Jason: "Do all must have"):** building the 11 must-haves from the readiness review (doc: https://claude.ai/artifact/X5pa5QZDpFCs4xVctdwC2u) on branch `claude/project-thread-u7m99b` (PR 2). Real-money trading stays off: the live broker (must-have 12) needs Jason's separate go-ahead.
- PR-1 done: dead-man heartbeat (`HEARTBEAT_URL`/`HEARTBEAT_FAIL_URL`) + phone kill switch over a private ntfy topic (`REMOTE_KILL_TOPIC`/`REMOTE_KILL_SECRET`, engage only) in `internal/heartbeat`; GET /api/v1/ops.
- PR-2 done: unattended Mac: self-check every 5 min (clock vs Alpaca, free disk, pmset sleep/autorestart, caffeinate, sleep detection with alert); launchd agent runs the server under `caffeinate -ism`; `make mac-setup [APPLY=1]`; docs/runbook.md.
- PR-3 done: account-level limits in safeguards (D-043): weekly loss 5%, drawdown from peak 10% (both engage kill switch + flatten), 4 entries/min (blocks), 20 orders/day (kill switch, no flatten). Releasing the kill switch re-arms from current equity.
- PR-4 done: safe upgrades. `storage.OpenSafely` copies the DB to `BACKUP_DIR/premigrate-*.db` before migrations (keeps 5), refuses newer or dirty schemas (names the backup); `make upgrade` (refuses with market + positions open unless FORCE=1, tests, builds to server.new, backs up, keeps server.prev, kickstarts the agent), `make rollback`, `make restore-db FILE=`.
- PR-5 done: broker-held protective stops (D-044): `internal/broker/alpacapaper/stops.go`, `storage.StopStore`, migration 000017; released before every other sell; executions booked as `broker_stop` exits; reconciliation accepts them. Tests with the fake Alpaca.
- PR-6 done: fill + cash reconciliation (D-045) in `safeguards/fills.go`; Alpaca `OrdersSince`; `alpacapaper.RemoteClientID`; tests.
- PR-7 done: continuous sessions (D-046): `Engine.StartContinuous`, API `continuous`, `CONTINUOUS=1 make sim-start`. Dashboard option pending (UI batch).
- PR-8 done: autopilot real-money rules (D-047) in `autopilot/live.go`: drift cap + anchors, holdout budget, consistency blocks, approval mode (propose/approve/dismiss/expire), API + OpenAPI. Tests.
- PR-9 done: paper-vs-sim fill calibration (D-048): paper fills keep the submit quote, `internal/calibration` report, `GET /api/v1/calibration`, `SIM_SLIPPAGE_AUTO` raises backtest/autopilot slippage, `fill_calibration` self-check. Tests.
- PR-10/11 done: `ACCOUNT_TYPE` cash|margin (D-049; cash trades a margin paper account as cash), readiness items for account type and the live data feed (SIP before real money). Tests.
- Dashboard cards done: Settings has account loss limits (state + fields), cash drift, broker-held stops, a margin-as-cash note, and a new "Unattended operation" card (heartbeat, phone kill switch, self-checks, paper-vs-sim fill calibration). SimControls can start a continuous session; Overview/Reports handle continuous sessions. Autopilot page has the proposal card (approve/dismiss), approval/holdout/anchor KPIs with re-anchor, and the new guardrail fields. New endpoint `GET /api/v1/broker/stops`. Vitest 20 files / 65 tests pass; Playwright safeguards + screens pass (fixed a stale PAPER badge assertion).
- Coding-model rule (Jason, 2026-12-21): prefer Ollama and local models for coding; use a hosted model only when Ollama is unreachable or its result isn't good enough, say so, and review/test local output before keeping it. This cloud session cannot reach Ollama on Jason's iMac (127.0.0.1:11434 unreachable), so the hosted fallback applies here.
- Final checkpoint 2026-12-21: go vet + go test ./... all pass; tsc, Vitest (65), vite build and Playwright (42 passed, 29 skipped by design) pass. README, ROADMAP (row 9a), NEXT_SESSION updated.
- Jason chose a paper soak before any live broker (D-050). Nice-to-haves started 2026-12-21 ("carry on"):
- NH-1 done: offsite backups + restore drills (D-051). Tests.
- NH-2 done: launchd log rotation (LOG_ROTATE_DIR set by the agent, gzip + truncate), API request/5xx/latency metrics in /ops and an `api` self-check, an `ollama` self-check. Tests.
- NH-3 done: stock-split entry gate + split alerts, possible-halt alert for stuck exits (D-052). Tests.
- NH-4 done: trade_updates WebSocket wakes order processing (D-053). Tests incl. reconnect.
- NH-5 done: seeded chaos tests for the paper broker (D-054), pass with -race.
- NH-6 done: tax.csv with estimated wash sales (internal/tax, D-055). Tests.
- NH-7 done: optional read auth with an HMAC session cookie (D-056). Tests.
- Nice-to-haves checkpoint 2026-12-21: go vet + go test ./... pass (chaos tests with -race too); tsc, lint, Vitest (65), vite build, Playwright (42 passed, 29 skipped) pass.
- Locked live broker (D-057, 2026-12-21; Jason chose "Build it now, locked" so it is ready when the 30-day run ends): live-only Alpaca client + stream (api.alpaca.markets only), `internal/live` (Keychain keys, arming state, typed phrase, capital cap, dry-run gate, tripwire auto-disarm), guard checks `live_armed` + `live_capital_cap`, readiness items updated (authorization/live_broker; track_record uses the longest completed session), `/api/v1/live` + arm/disarm, `make live-keys|live-status|arm-live|disarm-live`, "Real-money trading" card (now on the Real money page), LIVE / LIVE DRY RUN badge, `.env.example`, OpenAPI, runbook "Real money". Off by default; dry run by default; only Jason arms. Files: backend/internal/{live,broker/alpacapaper/{client,stream,broker}.go,app/realmoney.go,api/live.go,safeguards,config}, scripts/live.sh, frontend LiveTradingCard.
- Live broker checkpoint 2026-12-21: go vet + go test ./... pass; tsc, Vitest (21 files / 68 tests), vite build, Playwright (43 passed, 29 skipped) pass.
- Review fixes (D-059, 2026-12-21, Jason asked for a review of PR 2): capital cap prices open market buys per symbol and the gate re-checks the cap; arming nonce file `data/live-armed` so a restored database cannot stay armed; kill switch / reconciliation halt disarm at once (safeguards `OnTrip`); live-mode blockers fail closed on info stand-ins; no-op kill-switch release no longer resets loss limits; local token needs a loopback peer address. go vet + go test ./... pass.
- Next: Jason's paper soak and the 30-day run on his Mac (D-050). After that, if he wants real money, he follows docs/runbook.md "Real money" himself (dry run first).

**Full-product features (2026-12-20, branch `claude/project-thread-t7s4cn`, merged into u7m99b):** all 21 suggested features plus Jason's later asks are built and merged: performance, journal, reports, activity, settings, alerts, backups/CSV, mode badge, ⌘K, screener (D-034), risk presets + header switch (D-035), deeper backtesting/comparisons, regime filter + news/earnings (D-036), ORB second strategy (D-037), live updates + AI leaderboard (D-038), launchd/setup wizard/PWA (D-039), autopilot (D-040), AI strategy lab (D-041), paper broker + safeguards, off by default (D-042). Built with parallel worker agents in git worktrees, then merged and tested. Tests: Go `go test ./...` pass, Vitest 62/62, typecheck clean. Not yet verified on Jason's Mac: launchd agents, paper broker, screener against live Alpaca screener endpoints.

Phase 7 — Backtesting: **complete** (2026-12-20). Run from the dashboard (Backtesting page) or `make backtest FETCH=1`.
Phase 6 — Dashboard: complete (2026-12-20).
Phase 5 — Risk and Simulation Engine: **complete in code** (2026-12-20); a real forward run needs market data on Jason's Mac (Phase 8).
Phase 4 — Local AI: complete; `make ai-check` passed on Jason's iMac 2026-12-20 with `qwen3.8:27b` (19 GB, 3/3 valid, ~4.3 s warm, ~25 s cold, fully on GPU). Next: Phase 5 (risk + simulation engine).
Phase 3 — Strategy and Scanner: complete (2026-12-20).
Phase 2 — Market Data: complete; `make market-check` passed against the real Alpaca API on Jason's Mac (2026-12-20). His .env had used `ALPACA_SECRET`, which is now also accepted as an alias.
Phase 1 — Foundation: complete (pushed to GitHub branch `claude/project-thread-u7m99b`; no PR yet, per Jason).

## Completed
- 1.1 Handoff docs: CLAUDE.md, PROJECT.md (plan v1.1 verbatim), ROADMAP.md, PROGRESS.md, DECISIONS.md, NEXT_SESSION.md.
- 1.2 Go module (Go 1.27), `internal/config` (env + .env, validation, live trading rejected), `internal/logging` (slog JSON).
- 1.3 `internal/storage`: modernc SQLite (WAL, foreign keys, busy timeout), embedded golang-migrate migrations, migration 000001 (application_settings, audit_events, simulation_sessions), audit helper.
- 1.4 `internal/api`: GET /api/v1/health (503 when DB down/dirty), bearer-token guard on state-changing requests (denials audited), security headers, request logging; `internal/app` wiring + graceful shutdown; `cmd/server`; `docs/openapi.yaml`; `.env.example`.
- 1.5 `frontend/`: Vite + React 19 + TypeScript (strict) + Tailwind v4, pnpm; status page polling `/api/v1/health` through the Vite proxy; Vitest + Testing Library tests; oxlint.
- 1.6 `docker-compose.yml` (backend + frontend/nginx, 127.0.0.1 ports, named volume, Ollama via host.docker.internal), Dockerfiles, Makefile, README dev instructions.
- 1.7 Verification (see below).

## Phase 2 progress
Done:
- 2.0 Checked Alpaca docs (2026-12-20): bars `GET data.alpaca.markets/v2/stocks/bars` (default feed is sip → always send `feed=iex`; limit ≤10000 total, paginate on next_page_token); latest quotes `/v2/stocks/quotes/latest`; assets `paper-api/v2/assets/{symbol}`; calendar `paper-api/v3/calendar/XNYS` (v2/calendar marked legacy, used as fallback). Free plan: IEX only, 200 historical calls/min.
- 2.1 Migration 000002: symbols, market_bars, market_quotes, market_calendar, market_calendar_coverage.
- 2.2 `internal/market`: types, read-only `Provider` interface, `Calendar` (open/closed, holidays, early closes, next/previous session, expected bar starts), validation (bar sanity, forming bars, gaps/coverage, staleness, quote crossed/stale). Tests pass.
- 2.3 `internal/market/alpaca`: GET-only client with rate limiter (180/min), retries on 429/5xx, pagination, error mapping (401/403/404), v3→v2 calendar fallback. Tests against hand-made fixtures that follow the documented schemas, plus a test asserting only GET requests and no order/position paths.

- 2.4 sqlc wired (`backend/sqlc.yaml`, queries in `internal/storage/queries/market.sql`, generated `internal/storage/sqlcdb`). `storage.MarketStore` implements `market.Store` (fixed-width UTC timestamps so TEXT sorts; calendar coverage merging). `market.Service`: SyncCalendar / Calendar (fetch once, then cached), SyncSymbols, SyncBars (incremental from newest stored bar, skips forming bars, drops invalid bars), RefreshQuotes (+validation), SessionReport. Tests on temp SQLite pass.

- 2.5 Config: ALPACA_DATA_URL, ALPACA_TRADING_URL (paper host only), MARKET_SYMBOLS, MARKET_TIMEFRAME, MARKET_SYNC_ENABLED, MARKET_SYNC_INTERVAL_SECONDS. App builds the Alpaca client + `market.Service` when keys are set (otherwise `NoProvider`), and a background `market.Poller` when MARKET_SYNC_ENABLED=true (backfill at start, then polls while the session is open).
- 2.6 API: GET /api/v1/market/status, /market/bars, /market/quotes/latest; POST /api/v1/market/sync (token; audited as category=market). OpenAPI updated (v0.2.0). Auditor interface generalised to `Record(category, action, details)`.
- 2.7 `cmd/marketcheck` + `make market-check` (read-only check of calendar, assets, bars coverage/staleness and quotes using .env keys; `STORE=1` also saves into the DB). Tested against a fake Alpaca server.
- Recorded Jason's new directions: long-term autonomous live trading (D-018, ROADMAP phase 10, live stays disabled now) and monochrome shadcn/ui (D-019).

- 2.8 Frontend on shadcn/ui (new-york style, neutral base, fully grayscale theme incl. destructive/chart colours, light/dark from OS): Card, Badge, Button, Alert, Separator, Skeleton, Table, Tabs added via the shadcn CLI; `@/` path alias; `usePolling` hook; System card + Market data card (open/closed, next open/close in ET, feed, universe, last sync, IEX limitations). Vitest 6/6.

## Phase 3 progress
Done:
- 3.1 `internal/indicators`: EMA (SMA-seeded), RSI (Wilder), TrueRange/ATR (Wilder), session VWAP (bar VWAP-weighted), ROC, RelativeVolume (same time-of-day vs prior N sessions). Table tests.
- 3.2 Migration 000003 (strategies, strategy_parameters, signals with deterministic unique signal_uid) + sqlc queries; `storage.StrategyStore`.
- 3.3 `internal/strategy`: Strategy interface, explainable Evaluation (named entry/exit checks), Momentum v1 (long-only; entry = all checks, exit = any check; ATR stop/target; 0–1 score), params JSON overlay + validation + hash, `Manager` (registers defaults, persists param updates, survives restart), `Signal` with idempotent UID.
- 3.4 `internal/scanner`: loads stored bars (12 prior sessions), validates today's series, skips unusable/stale data, evaluates, records signals only while the market is open; keeps last result. Runs after every poller sync.
- 3.5 API: GET /strategies, PUT /strategies/{id}/params (token, audited), GET /signals, GET /scanner, POST /scanner/run (token, audited). Covered by app end-to-end test.

- 3.6 Dashboard Scanner card (per-symbol price/RSI/rel. volume/momentum/vs VWAP, setup badge, why-not reasons, recent signals) + OpenAPI v0.3.0. Vitest 8/8.

## Phase 4 progress
Done:
- 4.1 `internal/ai`: Provider interface; Ollama client (POST /api/chat, stream=false, think=false, `format` = JSON schema, temperature 0, seed 42, num_ctx); GET /api/tags model listing; `CheckLocalURL` (runtime must be loopback/private, no cloud AI). Strict `ParseRecommendation` (unknown fields rejected, enums, 0–1 confidence, symbol must match, reasoning required). Fake-Ollama tests.
- 4.2 Migration 000004 (model_configurations, ai_analyses) + sqlc queries; `storage.AIStore` (save valid and invalid analyses, list, per-signal lookup, per-model stats).
- 4.3 Versioned prompt `candidate-review-v1`: strategy evaluation, indicators, last 12 bars, risk context; never credentials or balances.
- 4.4 `ai.Analyzer` + app wiring: every new ENTER_LONG signal is reviewed; analysis stored; signal status set to `ai_reviewed` with the verdict. `AI_MODE` off|advisory|gate. `EntryVerdict` (gate): BUY with confidence ≥ AI_MIN_CONFIDENCE allows, anything else (invalid, timeout, missing) blocks the entry. Exits are never blocked.
- 4.5 API GET /ai/status, /ai/analyses, /ai/models/stats; OpenAPI v0.4.0; dashboard AI card (runtime, model installed, recent analyses, per-model stats). `cmd/aicheck` + `make ai-check` (lists models, runs a canned candidate N times, validates each response). Vitest 9/9.

## Phase 5 progress
Done (tested, committed):
- 5.1a `internal/money` (integer cents, explicit rounding), `internal/broker` (Broker interface, Order/Fill/Position/Trade/Account), migration 000005 (accounts, orders, fills, positions, trades, portfolio_snapshots, daily_risk_state, risk_events) + sqlc queries, `storage.SimStore`, `internal/simulation/types.go` (Session, Snapshot, DailyState, RiskEvent, Store).
- 5.1b `internal/broker/sim`: simulated broker (order + first fill in one transaction, idempotent client order id, ask/bid + slippage, fees, partial fills, limit orders, WorstPrice cap for stops, no shorting, no leverage, closed-market/stale-price rejection). Tests pass.
- 5.2 `internal/risk`: limits, sizing, named entry checks (min risk target is informational). Tests pass.

- 5.3 `internal/simulation` Engine + Pricer: entries via risk + AI verdict; stop (bid or bar low) / target / end_of_day / overnight_carry / daily_loss / session_end exits; snapshots every 5 min; restart reconcile; pause/resume/emergency-stop/stop.
- 5.4 Config (RISK_*, SIM_*), app wiring (signal → AI gate → engine; poller sync → scanner → engine.Tick; 1-minute sim loop), API (/simulation[/start|pause|resume|emergency-stop|stop], /account, /portfolio, /positions, /orders, /trades, /risk, /risk/events; token on POSTs, audited), OpenAPI v0.5.0, `scripts/sim.sh` + `make sim-*`.
- 5.5 Dashboard Simulation card (equity, P&L, halt/paused alerts, positions, recent trades, risk events). Vitest 11/11.
- Decisions D-023..D-026.

## Phase 6 progress
Done:
- 6.1 App shell: shadcn sidebar (collapsible), header with market open/closed + next open/close, live ET clock, session badge; hash routes: Overview, Positions & orders, Scanner & charts, Local AI, Risk & controls. Monochrome sidebar tokens.
- 6.2 Overview: KPI strip (equity, total P&L, today, positions/exposure, entries), equity curve (Lightweight Charts, grayscale, ET axis), open positions, recent trades, risk events, market + system cards.
- 6.3 Positions & orders page with tabbed tables (positions, orders, trades, fills) and counts.
- 6.4 Scanner page: candlestick + volume chart per symbol with signal and fill markers; scanner card.
- 6.5 Risk & controls: start / pause / resume / emergency stop (confirm dialog) / end session; API token kept in sessionStorage only; limits and execution model tables.
- 6.6 Tests: Vitest 14/14 (App routing, trading components); Playwright smoke 3/3 against a mocked API (`pnpm e2e`); `SCREENS=dir pnpm e2e e2e/screens.spec.ts` captures screenshots. Screenshots in project files phase6/.

## Phase 7 progress
Done:
- 7.1 `internal/backtest`: replay market (only completed bars visible; quote = last close ± half of a 10 bps spread, unusable if the last bar is >2 bars old), same scanner + engine + sim broker on a scratch SQLite (`storage.OpenScratch`) with a simulated clock (each bar end + 1 s). AI not replayed. Deterministic: fingerprint = hash of request, params, limits, execution and every bar.
- 7.2 Metrics: net P&L, return %, wins/losses, win rate, avg win/loss, profit factor, expectancy, max drawdown (cents + %), fees, entry signals, risk rejections by reason, exits by reason, P&L by symbol, halted days; equity curve from 30-min snapshots.
- 7.3 Migration 000006 `backtest_runs` (summary + full result JSON); `backtest.Manager` (one background run at a time, progress, optional history download via Alpaca read-only); API GET/POST /api/v1/backtests, GET /api/v1/backtests/{id} (POST needs token, audited); OpenAPI v0.6.0.
- 7.4 `cmd/backtest` + `make backtest FROM= TO= SYMBOLS= FETCH=1`; `make dev` runs backend + frontend together.
- Tests: backtest determinism/validation/no-lookahead, storage, API end-to-end. `go test ./...` all pass.

- 7.5 Dashboard Backtesting page (#/backtest): new-run form (symbols, dates, name, download history, token), live progress, runs table, selected run with KPIs, equity curve vs starting capital, exit/blocked/by-symbol breakdown, trades, assumptions + fingerprint. Screenshots in project files phase7/.
- Tests: Vitest 14/14, Playwright 4/4 smoke (+ screenshots 12/12), typecheck + oxlint clean; `go test ./...` all pass.
- Decision D-027 (backtest model).
- Backtest starting capital (+ optional limit scaling) and a Starting → Ending capital summary; theme toggle; automatic local API token (GET /api/v1/auth/local-token); `make env-sync`.

- Fractional shares (D-028), shadcn chart palette (D-029).
- AI Elements (D-030): Local AI page shows each analysis as a Trace (strategy proposal + exact prompt, raw reply, validation, reasoning, gate verdict) with a context-window hover; GET /ai/status gains `num_ctx`. Tests: Vitest 17/17, Playwright smoke 6/6, AI screenshots checked light + dark, go vet + api/ai tests pass. Files: frontend/src/components/ai/AnalysisTrace.tsx, src/lib/ai.ts, ui/{trace,hover-card,progress,collapsible}.tsx, AIPanel.tsx, e2e/mockApi.ts, backend api/ai.go, ai/analyzer.go.

- Market feeds (D-031): ALPACA_HISTORY_FEED=sip for backtest history (16-min SIP delay respected, IEX fallback with note), backtests prefer stored SIP bars, market status shows live + history feed, data-limitations text follows the live feed, market-check probes SIP. Tests: go test ./... pass (new market + backtest feed tests), Vitest 17/17, Playwright smoke 6/6.

- App icon "Chip chart" (D-032): sidebar logo, favicon, PWA/Apple icons regenerated. Branch fast-forwarded to the feature thread's work first. Tests: Vitest 48/48, Playwright smoke + PWA pass.

## In progress
Nothing. Next: Phase 8 prep.

## Remaining
Phase 1: only Jason's confirmation of defaults D-001…D-005 and merging the branch into main when Jason is ready.
Phases 2–9: see ROADMAP.md.

## Known bugs / limitations
- No Playwright yet (planned for Phase 6 when there are real pages).
- Real Alpaca and real Ollama both verified on Jason's Mac 2026-12-20. Ollama was installed via Homebrew and is not auto-started at login (`brew services start ollama`).

## Decisions made
DECISIONS.md D-001 … D-026. D-024 confirmed by Jason ($3 is a target only). D-001 to D-005 are defaults awaiting Jason's confirmation.

## Files created or modified
CLAUDE.md, PROJECT.md, ROADMAP.md, PROGRESS.md, DECISIONS.md, NEXT_SESSION.md, README.md, Makefile, docker-compose.yml, .gitignore, .env.example, docs/openapi.yaml, backend/** , frontend/** , scripts/.gitkeep

## Latest test results (2026-12-20, Phase 2)
- `go test -race ./...` all pass (api, app incl. market end-to-end against a fake Alpaca server, config, logging, market, market/alpaca, storage, cmd/marketcheck).
- Not yet run against the real Alpaca API (keys only on Jason's Mac): Jason runs `make market-check`.

## Earlier test results (2026-12-20, Phase 1)
- `make test`: go vet clean; go test pass (api, app, config, logging, storage); tsc typecheck clean; Vitest 3/3 pass.
- `make lint`: gofmt clean, oxlint clean.
- Native run: backend on 127.0.0.1:8080 creates ./data/microtrader.db, migrates to v1, health 200; unauthenticated POST → 401 and audit row; Vite dev server on :5173 renders "Healthy / Connected (schema v1) / Live trading Disabled".
- Docker Compose: both images build, backend container healthy, dashboard on 127.0.0.1:3000, `/api` proxied through nginx, token guard works.

## Exact next task
Phase 8 prep: see NEXT_SESSION.md.
