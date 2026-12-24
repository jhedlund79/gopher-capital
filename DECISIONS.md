# DECISIONS

Architecture decision log. Newest last. Entries marked **[DEFAULT — confirm with Jason]** were chosen as reasonable defaults and are easy to change; Jason has not confirmed them yet.

## D-001 Pure-Go SQLite driver (`modernc.org/sqlite`) — 2026-12-20 [DEFAULT — confirm with Jason]
- **Why:** no cgo, so cross-compiling and Docker builds stay simple on Apple Silicon and Linux. golang-migrate has a matching `database/sqlite` driver.
- **Trade-off:** somewhat slower than cgo `mattn/go-sqlite3`; irrelevant at this data volume.

## D-002 Toolchain: current stable Go, Node LTS, pnpm — 2026-12-20 [DEFAULT — confirm with Jason]
- Go 1.27 (`go.mod` pins it; `GOTOOLCHAIN=auto` downloads it if an older Go is installed). Node 22+ required, Node 26 LTS recommended. pnpm via Corepack.

## D-003 Docker Compose runs backend + frontend only; Ollama runs natively — 2026-12-20 [DEFAULT — confirm with Jason]
- **Why:** Docker on macOS cannot use the Apple GPU (Metal), so Ollama in Docker would be CPU-only. Containers reach Ollama at `host.docker.internal:11434`.
- Ports are published on `127.0.0.1` only.

## D-004 Local API token protects state-changing calls — 2026-12-20 [DEFAULT — confirm with Jason]
- `API_TOKEN` from `.env`. Any non-GET/HEAD/OPTIONS request under `/api/v1` needs `Authorization: Bearer <token>`. Empty token ⇒ those requests are refused (fail closed). Comparison is constant-time.
- **Trade-off:** single shared secret, no users. Fine for a localhost-only app. The frontend will need the token for control actions (Phase 6); decide then whether the browser holds it or the dev proxy injects it.

## D-005 Phase 1 creates only basic tables — 2026-12-20 [DEFAULT — confirm with Jason]
- `application_settings`, `audit_events`, `simulation_sessions`. The other 15 tables in `PROJECT.md` §9 arrive with the phase that uses them, each as its own migration, so their shape is designed against real code.

## D-006 Stdlib HTTP router and `log/slog` — 2026-12-20
- Go 1.22+ `net/http` supports method + path patterns; no framework needed. `slog` gives structured JSON logs with no dependency.

## D-007 Migrations embedded and applied at startup — 2026-12-20
- golang-migrate with an `iofs` source over `embed.FS`; the server migrates up on boot, so a fresh checkout just runs. A dirty migration state stops startup with a clear error.

## D-008 sqlc deferred until Phase 2 — 2026-12-20 (done: wired in Phase 2.4)
- Phase 1 has only a handful of trivial queries. sqlc (config + generated code) is introduced in Phase 2 when market-data queries make it worthwhile. Plan still calls for sqlc; this only changes timing.

## D-009 Config from environment, optional `.env` — 2026-12-20
- `.env` is loaded if present (real env vars win). Config is validated at startup; `TRADING_MODE` must be `simulation` and `LIVE_TRADING_ENABLED=true` is rejected outright in this phase.

## D-010 Frontend: Vite + React + TS + Tailwind; shadcn/ui and charts later — 2026-12-20
- Phase 1 only proves the frontend builds, tests, and talks to `/api/v1/health` through the Vite dev proxy (and nginx in Docker). shadcn/ui and Lightweight Charts are added in Phase 6 when pages exist.

## D-011 Docker database lives in a named volume — 2026-12-20
- The backend container runs as a non-root user; a `./data` bind mount is root-owned on Linux and failed to open. The `microtrader-data` named volume works on every OS. Native runs keep using `./data/`, so Docker and native runs have separate databases.

## D-012 pnpm installed directly, not via Corepack — 2026-12-20
- Node 25+ no longer bundles Corepack, so the frontend Dockerfile runs `npm install -g pnpm@<pinned>`. `package.json` still declares `packageManager` for local tooling.

## D-013 Frontend linting with oxlint — 2026-12-20
- The current Vite template ships oxlint instead of ESLint; kept as-is (fast, zero config).

## D-014 Market data prices stored as float64 / REAL — 2026-12-20
- Bars and quotes are observations used by indicators, which are floating-point anyway. The no-float rule in CLAUDE.md applies to accounting (cash, fills, P&L); Phase 5 converts prices to fixed-point at the simulated-broker boundary.

## D-015 Alpaca endpoints and feed — 2026-12-20
- Bars and quotes from `data.alpaca.markets` with `feed=iex` sent explicitly (API default is sip, rejected on the free plan). `adjustment=raw` for intraday work.
- Assets and the market calendar come from the **paper** trading host (`paper-api.alpaca.markets`), `GET` only. Calendar uses `/v3/calendar/XNYS`, falling back to `/v2/calendar` (marked legacy in the docs) on 404.
- Client-side limit of 180 requests/min (free plan allows 200), retries on 429/5xx with backoff honoring `X-RateLimit-Reset`.
- The client has no method that can send anything but GET; a test enforces it.

## D-016 Calendar coverage table — 2026-12-20
- `market_calendar_coverage` records which date ranges were fetched, so "no session on this date" (holiday) is distinguishable from "never fetched" (unknown → treat market as closed and refuse to trade).

## D-017 Only complete, valid bars are stored — 2026-12-20
- A bar still forming at sync time is skipped and fetched on the next sync, so the database never holds a partial candle. Bars failing sanity checks (non-positive prices, inconsistent OHLC, off-minute timestamps) are dropped and reported. Missing bars are reported as coverage warnings, not errors, because IEX legitimately has no bar for minutes without IEX trades.
- Staleness is an error only while the session is open: newest complete bar older than 3 bar lengths (configurable).

## D-018 Long-term goal: autonomous real-money trading after the simulation — 2026-12-20 (Jason)
- Jason wants the app, after the 30-day simulation and evaluation, to trade real money autonomously.
- **Nothing changes for Phases 1–8:** live trading stays disabled and unbuilt; `LIVE_TRADING_ENABLED=true` and non-paper Alpaca hosts are still rejected by config. Enabling real money will be its own phase (after Phase 9), built only when Jason explicitly authorizes it, with its own risk review.
- Integration path: call Alpaca's REST and WebSocket APIs directly from Go (not via the Alpaca MCP server).
- Shape for later: the market-data client (`internal/market/alpaca`) stays read-only. Order execution will be a separate `Broker` interface (Phase 5) implemented first by the local simulator, then by an Alpaca paper broker (Phase 9), and only later by an Alpaca live broker in its own package. Risk checks sit in front of every broker implementation, so swapping simulator → paper → live does not bypass them.

## D-019 UI: monochromatic design with shadcn/ui — 2026-12-20 (Jason)
- The dashboard uses shadcn/ui components with a monochrome (neutral grayscale) theme. Status is shown with text, icons and weight rather than color hues. Colour is reserved for nothing except, if ever needed, a single destructive/alert treatment.
- This moves shadcn/ui forward from Phase 6 to now (supersedes that part of D-010). Lightweight Charts still arrives in Phase 6, styled in grayscale.

## D-020 Momentum strategy shape — 2026-12-20
- Long-only (short selling is disabled by the plan). Entry requires *all* checks (trend EMA9>EMA21, close>EMA9, close>VWAP, RSI in (50,70), 6-bar ROC ≥0.2%, relative volume ≥1.5, ATR>0, price ≥$5, not in first 15 / last 30 minutes). Exit on *any* of: close<EMA9, close<VWAP, EMA9<EMA21, RSI≥80, ≤10 min to close. Stop = 1.5×ATR, target = 3×ATR. All values are experimental defaults stored in `strategy_parameters`.
- Every evaluation lists each named check with pass/fail and numbers, so any signal can be explained.
- Relative volume compares the same time of day across the previous 10 sessions (removes the intraday volume smile).

## D-021 Signals are idempotent and recorded only while the market is open — 2026-12-20
- `signal_uid` = strategy|version|params_hash|symbol|timeframe|bar|action, UNIQUE in SQLite, so re-scans and restarts never duplicate a signal. Scans while closed are informational only (shown in the dashboard, not stored).
- Scans skip a symbol when today's data is stale or has invalid bars (protection against stale/invalid data).

## D-022 Local AI: modes, gate fail-safe, local-only runtime — 2026-12-20
- `AI_MODE`: `off` (no AI), `advisory` (analyses stored and shown, never affect trades), `gate` (default when OLLAMA_MODEL is set). In gate mode the AI may only **veto entries**: an entry is allowed only if the model returned a valid BUY with confidence ≥ `AI_MIN_CONFIDENCE` (0.6). Invalid JSON, timeouts, runtime down, or any other action block the entry (fail safe). Exits, stops and risk shutdowns never wait for or depend on the AI.
- The AI cannot place orders, change risk limits, or see balances/credentials; it only receives the strategy evaluation, indicators and recent bars.
- `OLLAMA_BASE_URL` must be loopback or a private address (`ai.CheckLocalURL`); hosted AI is refused (CLAUDE.md: no cloud AI).
- Every request and raw response is stored (`ai_analyses`), including invalid ones, with model, prompt version, latency and tokens, so models can be compared (`/ai/models/stats`). Calls use temperature 0 and a fixed seed for repeatability.
- Model choice is Jason's on his Mac; `make ai-check` verifies any installed model. A ~14–20 GB quantized model fits his 32 GB machine; check the exact tag in the Ollama library before pulling.

## D-023 Money is integer cents — 2026-12-20
- Cash, cost basis, fills, fees, P&L, limits and snapshots are `money.Cents` (int64) and INTEGER columns. Market data prices stay float64 (D-014) and are converted at the boundary with an explicit direction: buys round **up**, sells round **down** (worst case for the trader). Whole shares only in v1 (no fractional shares).

## D-024 Risk per trade: $5 is a hard cap, $3 is an informational target — 2026-12-20
- The plan says "planned risk per trade $3–$5". With a $250 max position (= $500 exposure / 2 positions) and 1.5×ATR stops on 5-minute bars, planned risk is usually well under $3 (e.g. 2 shares × $0.30). Enforcing $3 as a floor would block almost every trade, so the sizer targets the $5 cap and records "below $3 target" as a non-blocking check on every entry. **Confirmed by Jason 2026-12-20: keep $3 as a target only.**
- Position size = min(by $5 risk, by $250 position value, by remaining $500 exposure, by available cash).

## D-025 Simulated execution model — 2026-12-20
- Market buys fill at the stored ask + 5 bps slippage (min 1 cent/share), sells at the bid − slippage. Limit orders fill only when marketable and never through the limit. Fees: $0 commission (Alpaca stocks are commission-free) plus 0.3 bps on sells (≥1 cent) as a conservative stand-in for SEC/FINRA fees. All configurable (`SIM_*`).
- Partial fills: each fill is limited to the displayed size at the touch (1 share per size unit, the conservative reading); the remainder works on later ticks. Unfilled entry remainders are canceled after 2 minutes.
- Quotes older than 2 minutes are not executable. If no usable quote exists, exits (only) use the last complete bar's close ± a 20 bps assumed spread (`bar_fallback`, ≤15 minutes old), flagged on the fill.
- Stops are checked against the bid **and** the low of every complete bar since entry. A stop touched between polls exits at no better than the stop price minus slippage, even if the price has recovered (`WorstPrice`).
- Order + first fill are one SQLite transaction; client order id `entry|<signal uid>` makes resubmission idempotent.

## D-026 Position management policy — 2026-12-20
- Intraday only: every position is closed 10 minutes before the close (`end_of_day`); anything still open on a later date is closed at the first tick (`overnight_carry`).
- Daily loss shutdown: when equity − start-of-day equity ≤ −$10 (realized + unrealized), the day is halted (persisted), working entry orders are canceled and **all positions are closed at market** (`daily_loss`). No new entries until the next exchange date.
- Pause: no new entries, positions still managed. Emergency stop: pause + cancel all orders + close all positions. Stop/abort requires a flat book. At the 30-day end: no new entries, close positions, then mark completed.
- Restart: the active session resumes; stale entry orders are canceled; cash and positions are replayed from fills and a mismatch pauses the session (resume refuses until it reconciles).

## D-027 Backtest model — 2026-12-20
- A backtest replays stored bars through the **same** scanner, strategy, risk engine and simulated broker as the forward simulation, on a throwaway SQLite database, with a simulated clock that steps to each bar end + 1 s. Only completed bars are visible (no look-ahead).
- Historical quotes are not available on IEX, so the quote is the last completed bar close ± half of an assumed 10 bps spread; it is unusable if the last bar is more than two bars old (no trading through gaps). Slippage, fees, the $5 risk cap, exposure, daily-loss and end-of-day rules are the live settings.
- The local AI is **not** replayed (it would take hours and is not deterministic); backtests measure the deterministic strategy + risk rules. Partial fills are off (no displayed size).
- Each run stores its request, strategy params hash, limits, assumptions and a fingerprint (hash of inputs + every bar); same inputs give the same result. One run at a time in the background; history can be downloaded first (read-only Alpaca calls).
- 2026-12-20 (Jason's request): a backtest can set its own starting capital ($100–$10M). With "Scale risk limits with capital" (default on in the dashboard), exposure, position value, risk per trade and the daily loss limit are multiplied by capital / configured capital; position and trade counts stay the same. Without it, the $1,000-sized dollar limits apply unchanged. The choice is recorded in the run's assumptions and fingerprint.

## D-028 Fractional shares — 2026-12-20 (Jason chose this)
- The simulator and risk sizing trade fractional shares, so the $250 position cap works for any share price (e.g. AXP at ~$290 buys ~0.86 shares). Alpaca supports fractional orders, so this matches a future real account.
- Quantities are stored as integer **micro-shares** (`money.Shares`, 1 share = 1,000,000); SQLite columns stay INTEGER (migration 000008 multiplied existing rows by 1e6). JSON shows decimal shares.
- Value = price × qty rounded up to a cent for buys and down for sells (`money.ValueUp/ValueDown`); sizing rounds the quantity down (`money.SharesFor`), so cost never exceeds a limit. Minimum order $1 (`Limits.MinOrderValue`). Partial sells prorate cost basis exactly (`money.Prorate`).
- `SIM_FRACTIONAL_SHARES=false` returns to whole shares.

## D-029 Chart colours from shadcn/ui's chart palette — 2026-12-20 (Jason)
- Charts use shadcn/ui's neutral-theme chart tokens `--chart-1..5` (light: orange, teal, slate blue, yellow, amber; dark: blue, green, amber, violet, red), plus `--chart-up` (chart-2) and `--chart-down` (chart-1 light / chart-5 dark) for rising and falling prices. Everything else stays monochrome (D-019).
- Lightweight Charts can't read CSS oklch variables, so `chartColors()` in `src/lib/chartTheme.ts` resolves them to rgb at draw time; charts redraw on theme change. New charts must use `chartColors()` (or Tailwind `chart-*` classes for HTML), never hard-coded hues.

## D-030 AI Elements for AI explanations — 2026-12-20 (Jason)
- Jason asked to use shadcn/ui AI Elements where they fit. They are copy-in patterns, so we use the shadcn `Trace` component (installed from the `radix-vega` registry style, since `new-york-v4` has no `trace` item) plus HoverCard, Progress and Collapsible.
- `src/components/ai/AnalysisTrace.tsx` shows each stored model review as a Chain of Thought: strategy proposal (collapsible exact prompt, Tool pattern), model reply (collapsible raw JSON), schema validation, Reasoning (collapsible, with risk flags), and what the deterministic gate did. A Context hover shows prompt + reply tokens against `num_ctx` (now in GET /ai/status).
- The gate line is computed client-side by `gateVerdict()` in `src/lib/ai.ts`, which mirrors the backend `EntryVerdict`; it is explanation only. Shadow (leaderboard) models get no gate line.
- Skipped: `code-block` (would overwrite our custom Button and pull in a highlighter); raw text uses a styled `<pre>`. Trace and HoverCard were patched to Radix `data-[state=…]` selectors and a local `shimmer` utility, since the radix-vega CSS isn't installed.
- Reuse `AnalysisTrace` wherever AI reasoning is shown (trade journal, tuner explanations) instead of new layouts.

## D-031 SIP history for backtests; live feed stays a .env choice — 2026-12-20 (Jason)
- New `ALPACA_HISTORY_FEED` (default `sip`). History downloads for backtests use it; SIP requests end 16 minutes before now because Alpaca's free plan refuses the latest 15 minutes of SIP. If Alpaca still refuses SIP (403 → `market.ErrNotPermitted`), the download falls back to IEX and the backtest says so in its warnings.
- Backtests replay the history feed only when every symbol has bars stored for it in range; otherwise they use the live feed with a warning. The feed is part of the fingerprint and shown on each result.
- `ALPACA_DATA_FEED` (iex | sip) remains the live feed for polling, quotes and the simulation. It is a .env setting (restart to apply), not a dashboard toggle, so a running 30-day session can't switch feeds mid-run by accident. Real-time SIP needs the paid Algo Trader Plus plan. A session records the feed it started with.
- Market status returns `history_feed` and `history_note`; data-limitations text follows the live feed (`market.FeedLimitations`). `make market-check` probes SIP history access with Jason's keys.

## D-032 App icon "Chip chart" — 2026-12-20 (Jason picked it)
- The mark is a chip outline with pins and a rising line (24 x 24 grid, round caps). `src/components/AppLogo.tsx` draws it in currentColor for the sidebar header (inverts with the theme); `scripts/gen-icons.py` draws the favicon, PWA and Apple touch icons from the same coordinates, white on #0a0a0a. Regenerate with `python3 scripts/gen-icons.py` after any change.
- **Replaced 2026-12-22 (Jason):** the icon is now his gopher picture (`docs/images/app-icon-source.png`). The tab icon and sidebar logo are transparent, so dark mode shows no white box (Jason); the installed-app icon keeps a white tile because the system shows one icon in both modes. `scripts/gen-icons.py` makes the installed-app icons from the whole picture, and the browser tab icon and sidebar logo from a close-up of the face, which stays readable when small.
- **App name (2026-12-22, Jason picked it):** shown as "Gopher Capital", formerly MicroTrader AI. At first only the text people see changed; D-073 changed the rest.

## D-033 Full-product features beyond the plan — 2026-12-20 (Jason asked for all 21)
Added on branch `claude/project-thread-t7s4cn`: performance, trade journal, 30-day/daily reports, activity log, settings overrides (stored in `application_settings` as `settings.<section>`, validated, never able to enable live trading), alerts (macOS + optional ntfy, deduped), nightly `VACUUM INTO` backups + CSV export (formula-injection guarded), mode badge, ⌘K palette. Reporting reads use hand-written SQL (`storage.InsightsStore`) rather than sqlc to keep large read-only joins readable.

## D-034 Daily screener and effective universe — 2026-12-20 (Jason prioritised)
Alpaca most-actives (top 50) and top gainers (top 30) are merged and ranked, filtered (ticker format, exclude list, max move %, min/max price, active tradable US equity on a listed exchange). Runs ~9:20 and ~9:50 ET plus on demand. Effective universe = watchlist ∪ today's picks ∪ open positions, capped at 60 symbols (Alpaca 200 calls/min). Picks only widen what is scanned; every entry still needs a signal and the risk engine. Backtests do not replay the screener (no historical lists; survivorship bias). Last result stored as `screener.last`.

## D-035 Risk-appetite presets — 2026-12-20 (Jason)
Conservative / Balanced / Aggressive in `internal/profiles` bundle risk limits and momentum entry filters. Balanced = plan defaults. All respect exposure ≤ starting capital and the $5 per-trade cap. Switchable from the header, Overview, Settings and ⌘K (token + confirm, audited, no restart). Hand edits show as "Custom". Backtests accept `profile`, and comparisons replay up to 4 variants with a walk-forward split (migration 000010).

## D-036 Market regime and news/earnings — 2026-12-20
Deterministic SPY (optional QQQ) regime from 20/50-day EMAs plus intraday drawdown; risk_off blocks (or shrinks) new entries through risk-engine gates that never touch exits; same function in backtests. Alpaca News headlines cached (migration 000011); Alpaca has no earnings calendar, so earnings are detected from headlines and labelled so; skip-earnings-day on by default. AI prompt v2 adds the regime and up to 5 sanitised headline titles marked untrusted.

## D-037 Multiple strategies — 2026-12-20
Opening-range breakout added beside momentum (ORB off by default). Strategies enable/disable via `strategies.enabled`; at least one stays on. All entries pass one risk engine. Trade attribution comes from the entry order's signal UID; performance, reports and backtests break P&L down by strategy.

## D-038 Live updates and AI leaderboard — 2026-12-20
Server-sent events (`GET /api/v1/events/stream`) from a bounded in-process bus; no secrets or settings values in payloads; polling stays as fallback; no Alpaca websocket (one IEX connection, ~30 symbols, and 1-minute polling already suits 5-minute bars). Up to 3 shadow Ollama models review signals after each decision, never affecting it; verdicts in `ai_shadow_verdicts` (migration 000013), scored on the AI models page.

## D-039 Start at login, setup wizard, PWA — 2026-12-20
`FRONTEND_DIR` makes the Go server serve the built dashboard (single process). launchd agents `com.microtrader.server` and `com.microtrader.ollama` via `make install-agents` (not yet run on a real Mac). `GET /api/v1/setup/status` returns booleans only. The service worker caches the app shell only, never API responses.

## D-040 Autopilot: guarded autonomous tuning — 2026-12-20 (Jason: "as autonomous as possible")
The autopilot may change strategy parameters and activate AI-designed rule strategies without human approval, only when walk-forward guardrails pass on the full stored history: 30% held out; beat out-of-sample net P&L by max(10%, $2); drawdown no worse than current +10% plus 1% of capital; ≥6 trades per half; parameter step ≤25% of range; one promotion per cycle; 72h cooldown; 5-session monitoring with automatic rollback; auto-pause after 2 rollbacks in 14 days. Risk limits, the $5 cap, exposure ≤ capital, position caps and the kill switch are never tunable. Every change is stored (migration 000015), audited (`autopilot`), alerted and revertible in one click. The local AI may propose candidates and explain changes; backtest numbers decide.

## D-041 AI strategy lab — 2026-12-20 (Jason: "use AI to come up with its own strategy")
AI-designed strategies are declarative RuleSpec JSON over a fixed feature whitelist (`internal/rules`), compiled by our code; model-written code is never run. Invalid output is dropped. Candidates (local AI or 5 built-in seeds) are scored on all stored history with a 70/30 split; activation requires passing the lab gates (migration 000014). The autopilot proposes new specs each cycle, replays them with the enabled strategies, re-checks the lab gates and activates at most 3 rule strategies; rollback retires them. Store lives in `internal/lab/labstore` to avoid an import cycle.

## D-042 Paper broker and safeguards (off by default) — 2026-12-20
`internal/broker/alpacapaper` talks only to `https://paper-api.alpaca.markets` (constructor and every request refuse other hosts), uses fixed `client_order_id`s, and resolves uncertain sends by lookup, never by resending. Used only with `TRADING_MODE=paper` and `PAPER_BROKER_ENABLED=true`; the simulator stays the default. Safeguards run after the risk engine and before entries (never exits): persistent kill switch (API, dashboard, `make kill-switch`), reconciliation halt, buying power/settlement/day-trade limits read from the account, max notional, price collar, stale-quote guard. The live-readiness checklist is informational: `live_trading_allowed` is always false. There is still no live order code.

## D-043 Unattended operation and account-level limits — 2026-12-20 (Jason: build all production must-haves)
- Dead-man's switch: the app pings an outside check (`HEARTBEAT_URL`, healthchecks.io style) every minute while healthy; while unhealthy it pings `HEARTBEAT_FAIL_URL` or stays silent. "Unhealthy" = database down, kill switch engaged, reconciliation or account-limit halt, stale data while open, or a failing critical self-check (clock off by >5 s, disk below `MIN_FREE_DISK_MB`). The URL is never logged or shown.
- Phone kill switch: the app subscribes (outbound only) to a private ntfy topic. `kill|stop <secret>` engages, `flatten <secret>` engages and closes everything. There is deliberately no remote release, resume or buy. Only messages published after the listener started count.
- The launchd agent runs the server under `caffeinate -ism`; `make mac-setup` checks/sets pmset (sleep 0, autorestart 1, powernap 0) and reports auto-login, FileVault and auto-update risks. A wall-vs-monotonic clock gap of 3+ minutes is reported as "the Mac was asleep".
- Account limits (safeguards config, editable, never tunable by the autopilot): weekly loss 5% (equity vs 7 days ago or since re-arming), drawdown 10% from the peak since re-arming → kill switch + flatten; >20 orders in an exchange day → kill switch without flatten (runaway breaker); ≥4 entries in a rolling minute → entry blocked. Releasing the kill switch re-arms the limits from the current equity. A new session (new account) starts tracking afresh.

## D-044 Broker-held protective stops — 2026-12-20
- With the paper broker (and any future live broker), every open position also has a DAY stop (market) sell order resting at Alpaca for its full quantity at the position's stop price (`BROKER_PROTECTIVE_STOPS=true` by default). Alpaca accepts fractional stop orders with DAY time in force; bracket/OTO orders do not take fractional quantities, so the stop is placed after the entry fills, on the next order-processing tick.
- Stops are recorded first (`protective_stops`, migration 000017) and use deterministic client ids `mt-stop-<hash(account|symbol|seq)>`, so an uncertain placement is resolved by lookup, never by resending.
- Before any other sell of a symbol the broker cancels its resting stop and waits for Alpaca to confirm (Alpaca holds shares for open sell orders). If the stop filled meanwhile, its fill is booked as an exit order with reason `broker_stop`, and the new sell is refused locally as larger than the position.
- Quantity or price changes replace the stop (cancel, then place). Stops are only placed while the market is open; positions are intraday, so DAY expiry at the close is intended. The engine's own minute-by-minute stop checks remain as a second line.
- Reconciliation treats open `mt-stop-` sell orders as expected while the local book holds the symbol, and flags one for a symbol the book does not hold.

## D-045 Fill and cash reconciliation with the broker — 2026-12-20
- Besides positions and open orders, reconciliation (every minute, paper broker) now compares, for the last 3 days: every final local order with fills against Alpaca's record of the same order (filled quantity exact, average price within 1 cent), and Alpaca orders with fills that this app never placed (manual trades). Orders that changed in the last 2 minutes are skipped (a fill may be booked on one side first). Protective-stop executions map to their local `broker_stop` exits.
- Cash: the local ledger is the session's virtual capital, not the Alpaca account, so the check is on movements. A baseline pairs Alpaca cash with local cash when nothing is in flight; afterwards both must move by the same amount within $1 + 2 cents per fill (local fees are estimates). Deposits, withdrawals, paper-account resets, real fees or outside trades show up as drift.
- Problems feed the existing rule: two mismatching checks in a row halt entries until cleared. Clearing a halt re-baselines cash from the balances at that moment (the person has looked at the account). The latest drift is shown in the reconciliation state (`cash_drift_cents`).

## D-046 Continuous sessions — 2026-12-20
- Production use is ongoing, not a 30-day run. `POST /api/v1/simulation/start {"continuous": true}` (or `CONTINUOUS=1 make sim-start`) starts a session with no planned end. It is stored as a duration of 36,500 days (`simulation.ContinuousDays`) so every existing end-of-session rule and the schema (duration_days > 0) stay unchanged; `continuous` in the session JSON is derived from that.
- Everything that matters day to day already rolls over per exchange date: daily loss state, trade counts, daily reports, account-level weekly/drawdown limits (D-043). The 30-day final report is generated only when a session ends (on Stop for a continuous one).
- The 30-day simulation (Phase 8) still uses the configured `SIMULATION_DURATION_DAYS`.

## D-047 Autopilot rules for real money — 2026-12-20
- **Drift cap:** each parameter stays within `max_drift_pct` (default 50%) of its range from an anchor, however many 25% steps it takes. The anchor is the strategy's parameters when the autopilot first saw it, or whatever a person last accepted (`POST /autopilot/reanchor`).
- **Holdout budget:** every out-of-sample replay "peeks" at the held-out sessions; after `holdout_budget` (default 40) peeks on one holdout, finalists are marked `not_applied` until the holdout has rolled forward by a fifth of its length. This limits winners found by repeated testing on the same data.
- **Consistency:** the holdout is cut into `consistency_blocks` (default 3) blocks; a winner may trail the current settings in at most one.
- **Approval:** with `require_approval`, or whenever real money is at stake (`LIVE_TRADING_ENABLED`, which cannot be on today), a winner becomes a proposal (`action=promote, status=proposed`) that changes nothing until approved (`POST /autopilot/approve/{id}`; re-checked against the current settings, then monitored) or dismissed; proposals expire after 72 hours and a newer one replaces an older one. Unapplied proposals do not start a cooldown.
- For the future live phase: a change should run its monitoring period on paper or simulation before it is proposed for the live account. That is part of the live-trading build (needs Jason's authorization, D-018).


## D-048 Paper-vs-sim fill calibration — 2026-12-20
- The paper broker records the quote at submit (in memory) and books each fill with that quote's bid/ask and the touch (ask for buys, bid for sells) as its base, so `fills.slippage_cents` for `alpaca_paper` fills is real slippage. A restart loses pending quotes; those fills are left out.
- `internal/calibration` measures slippage in bps against the touch over the last 90 days of paper fills (all accounts). After 30 measured fills it recommends the 75th percentile rounded up, capped at 100 bps (larger values mean a stale quote, not slippage).
- `SIM_SLIPPAGE_AUTO` (default true): backtests and the autopilot use `max(SIM_SLIPPAGE_BPS, recommended)`. Calibration only ever makes the model more pessimistic. The live simulation engine keeps `SIM_SLIPPAGE_BPS`; raise it by hand if the report says so.
- `GET /api/v1/calibration` shows the report; the self-check adds a `fill_calibration` check that fails when real fills are worse than configured.

## D-049 Account type and live data feed — 2026-12-20
- `ACCOUNT_TYPE` (cash | margin, default **cash**) declares the account the app plans to trade in. FINRA Regulatory Notice 26-10 replaced the PDT rule with an intraday margin standard, so a cash account is no longer about avoiding day-trade counts; it is about no borrowing, no margin calls and settled-cash-only buys (T+1, no good-faith or free-riding violations), which suits a ~$1,000 account.
- With cash, a margin Alpaca paper account is traded as cash: buying power is capped at non-marginable funds and settlement is enforced. The account snapshot shows `broker_type` when this happens.
- Readiness checklist adds `account_type` and `data_feed`. IEX stays fine for paper; the checklist marks it not met for real money and asks for `ALPACA_DATA_FEED=sip` (paid plan). Nothing switches automatically.

## D-050 Paper soak before any live broker — 2026-12-21
- Jason chose "Paper soak first": run on Alpaca paper (TRADING_MODE=paper, PAPER_BROKER_ENABLED=true, BROKER_PROTECTIVE_STOPS=true) for a few weeks before deciding on the real-money broker (must-have 12). No live order code is written until he decides after the soak.
- What to watch during the soak: reconciliation halts (none expected), cash drift, protective stop placements and fills, fill calibration reaching 30 fills, loss-limit and breaker trips, heartbeat gaps.

## D-051 Offsite backups and restore drills — 2026-12-21
- `BACKUP_OFFSITE_DIR` (empty = off; e.g. iCloud Drive or an external drive) receives a copy of every backup, written to a `.partial` name and renamed; newest `BACKUP_OFFSITE_KEEP` (30) kept. The database holds no keys.
- Every backup is restore-drilled (opened read-only: integrity check, schema version equals the app's, session/order/fill counts). Result stored under settings key `backup.last_drill`; failures alert. `POST /api/v1/backups/drill`, `make backup-drill`, and a Settings button run it on demand.
- The self-check adds a `backups` check: newest backup ≤ 4 days old, offsite configured, last drill OK.

## D-052 Stock splits and trading halts — 2026-12-21
- Splits come from Alpaca's corporate actions endpoint (GET only), refreshed once per exchange day for the universe and open positions. Stored bars are unadjusted (`adjustment=raw`), so an entry gate `stock_split` blocks a symbol from its ex-date for 5 calendar days; a split ahead on a held symbol alerts. Backtests restate bars across splits since D-065.
- Halts: an exit that has worked for 3 minutes while the symbol's newest quote is 2+ minutes old (or missing) during market hours raises one "possible trading halt" alert per order and an audit event. The order keeps working; nothing else can trade a halted stock. Entries were already blocked by the stale-quote guard.

## D-053 Order updates by streaming — 2026-12-21
- With the paper broker active and `BROKER_TRADE_STREAM=true` (default), the app keeps a WebSocket to `wss://paper-api.alpaca.markets/stream` (no other host accepted; library `github.com/coder/websocket`), authenticates and listens to `trade_updates`.
- Events are only a wake-up: within ~250 ms the engine runs the broker's normal REST order refresh (`Engine.ProcessOrders`), which books fills by cumulative delta. Duplicated, missed or out-of-order events change nothing; the once-a-minute processing stays as the fallback. Reconnects back off up to a minute. The ops page shows the connection, and a `trade_stream` self-check fails (non-critical) while it is down.

## D-054 Chaos tests — 2026-12-21
- `alpacapaper/chaos_test.go` runs 12 seeded random sessions (60 steps each) of buys, sells, order processing, Alpaca-side fills/cancels and process restarts, with 30% of requests failing as connection refused, a proxy 503, or a response lost after Alpaca handled it. After the network heals: no client order id reached Alpaca twice, every local order is final with the same filled quantity as Alpaca, and the local position equals Alpaca's net fills. Run with `-race`; reproducible by seed.
- Ollama outages are covered by the AI package tests (gate fails safe: no trade).

## D-055 Tax export — 2026-12-21
- `GET /api/v1/export/tax.csv?year=YYYY[&session=]` (and a Settings button): one Form 8949-style row per closed trade (description, dates acquired/sold in New York time, proceeds net of fees, cost basis, code W with the disallowed amount, gain after adjustment, term), then a total line.
- Wash sales are estimated: a loss is (partly) disallowed when the same symbol is bought within 30 days before or after the sale by a different trade that was still open on or after this lot's purchase, prorated by replacement shares. No lot chaining or basis carry-forward. It is for reconciling against Alpaca's 1099-B, which is authoritative; simulated sessions have no tax effect.

## D-056 Optional read authentication — 2026-12-21
- `API_READ_AUTH` (default false). When true, every GET/HEAD under `/api/` except `/api/v1/health` and `/api/v1/auth/local-token` needs `Authorization: Bearer $API_TOKEN` or the `mt_session` cookie. The cookie (HttpOnly, SameSite=Strict, Path=/api/) holds an HMAC keyed by the token, never the token, so links, CSV downloads and the event stream work. The local-token handshake sets it; a typed token gets it from `POST /api/v1/auth/session`. Terminal scripts send the bearer token on reads.
- Default stays off: the server binds to 127.0.0.1 and `DASHBOARD_AUTO_TOKEN` already hands the token to any local program that asks, so read auth mainly matters together with `DASHBOARD_AUTO_TOKEN=false`.

## D-057 Locked real-money broker built now — 2026-12-21
- Jason asked for the real-money code to be "available as soon as the initial 30 day run is done" and chose "Build it now, locked". This is his explicit authorization (D-018) to **build** the live broker. It is not an authorization to trade: enabling and arming stay his own steps. It replaces the D-050 hold on writing live order code; the paper soak itself still runs first.
- Layers, all required for a real order: `TRADING_MODE=live` + `LIVE_TRADING_ENABLED=true` in `.env` (the config refuses one without the other); live keys read from the macOS Keychain, never `.env`; a client that can only reach `api.alpaca.markets`; Jason arms it with `make arm-live` and a typed phrase, only when the readiness checklist is met and the kill switch is off; a capital cap (`LIVE_MAX_CAPITAL`, default $100; since D-072 two limits in Settings) on money at risk; `LIVE_DRY_RUN=true` by default, which logs the orders it would send and sends none.
- The kill switch, any loss limit, a reconciliation halt or a restart with a changed cap disarms it. Disarming never blocks exits. Autopilot changes always wait for approval while live.
- Built as: `alpacapaper.NewLiveClient` (host-locked transport, no redirects; the paper client still refuses the live host), `LiveStreamURL`, `internal/live` (Keychain keys via `/usr/bin/security`, service `LIVE_KEYCHAIN_SERVICE`, accounts `key_id`/`secret`; a key id starting with PK is refused; arming state in settings `live.state`; `Gate` wraps the live API: dry run refuses every order as "dry run: not sent" and records it, a buy needs arming and no tripwire, sells and cancels always pass), guard checks `live_armed` and `live_capital_cap` (cost basis of live positions + open buys + this order ≤ cap, fail closed), `GET /api/v1/live`, `POST /api/v1/live/arm|disarm`, `make live-keys|live-status|arm-live|disarm-live`, a Settings card and a LIVE / LIVE DRY RUN badge.
- Arming is only possible with `LIVE_DRY_RUN=false`; dry run needs no arming because nothing can be sent. The readiness item `track_record` now uses the longest completed session, so starting the live session does not hide the finished 30-day run.

## D-058 Long-term picks: research ranking for larger buys — 2026-12-21
- Jason asked for "the 10 best to invest in based on historical data and news coverage" and chose **price ranking plus AI news** on a decision card. He also wants his AXP employee stock scored against the list. It is research only: `internal/longterm` has no broker and places nothing; the page says it is not financial advice and that a holding's rank is not a buy/hold/sell call.
- Universe: ~110 large US stocks (roughly the S&P 100, `longterm.DefaultUniverse`) plus holdings (default `AXP`), benchmark SPY. Alpaca has no fundamentals, so inputs are prices and headlines only.
- Price score, re-ranked monthly from split- and dividend-adjusted daily closes (`adjustment=all`, fetched on demand by `market.Service.AdjustedDaily`, never stored: the bars table stays raw for the simulation): z-scores across the list of 12-1 month momentum (×0.45) and distance above the 200-day average (×0.20), minus 6-month volatility (×0.20) and 1-year max drawdown (×0.15), clipped to ±3. Stocks below their 200-day average are skipped (toggle).
- News: the top 20 price-ranked stocks plus holdings get their last 30 days of headlines (only articles tagged with that symbol, sanitised, ≤15) read by the local model with a JSON schema: score −1..1, red_flag, one-line summary. Score × 0.5 is added to the price score; a red flag drops the stock (toggle). Any AI or fetch failure means no nudge (fail safe), shown as "not scored".
- Backtest: month-end signal, trade at the next day's close (no look-ahead), equal-weight top N, empty slots in cash, 10 bps per unit of turnover, vs buy-and-hold SPY; CAGR, drawdown, Sharpe, months ahead, per-year table. News is not replayed (too slow for years of headlines). Survivorship bias from today's list is stated on every result.
- Floats are fine here: these are ratios for ranking, not accounting values.
- State (config, latest ranking, latest backtest) is JSON in `longterm_state` (migration 000018). Jobs run one at a time in the background (45 min cap); the page polls `GET /api/v1/longterm`.

## D-059 Review fixes for PR 2 — 2026-12-21
A code review of PR 2 (Jason asked for one) found seven issues; all fixed:
- **Capital cap:** open market buys are valued at their own symbol's current ask (was: the new order's price), limit buys at their limit; a missing price fails closed. The live gate checks the cap again right before sending any buy, whatever path it came from.
- **No re-arming from a restore:** arming writes a random nonce to `data/live-armed` (next to the database, never backed up) and to the state; startup disarms unless they match, so `make restore-db` or a copied database can never bring back an armed state. Disarming deletes the file.
- **Immediate disarm:** engaging the kill switch (including a loss-limit breach) or a reconciliation halt disarms live trading at once through a safeguards hook, not at the next minute check.
- **Arming blockers fail closed:** in live mode every readiness item that is not met, including an "info" stand-in such as the simulator answering for the broker account, blocks arming; only the deliberate notes (`live_locked`, `day_trading`) do not.
- **Loss limits:** releasing a kill switch that is already off (and with no loss halt) changes nothing; before, it reset the peak equity and weekly start.
- **Local token:** `/auth/local-token` also requires the connection's real peer address to be loopback; the Host header alone could be forged from the network when APP_HOST is not 127.0.0.1. Behind Docker's proxy the dashboard asks for the token instead.
- Not changed (by design): the dashboard still receives the API token from the local handshake when `DASHBOARD_AUTO_TOKEN=true`; set it to false to keep the token out of the browser.

## D-060 Daily bug check during the paper run — 2026-12-21
- Jason: "Monitor daily for bugs and fix automatically after close". A weekday scheduled task on his Mac checks the run after the close, fixes bugs and installs with `make upgrade`. Bug fixes only: no changes to risk limits, strategy settings, live trading or data, and no pull requests.
- Signal statuses are mapped to the existing CHECK values rather than widening the constraint (which would rebuild the signals table mid-run): submitted = accepted, refused = rejected, nothing to act on = expired.

## D-061 Profit check before real money — 2026-12-21 (Jason: build the five suggested features)
- The readiness checklist asked only for a completed 30-day run, not a profitable one. New required item `profit_check`: the **most recently finished** run of 30+ days (never the best one, so a later losing run counts) must have 30+ closed trades, a profit after spread, slippage, fees **and** market data, and beat holding SPY over the same days. No stored SPY prices, an error or no run = not met.
- `MARKET_DATA_MONTHLY_COST` (default 99) is Alpaca's paid SIP plan, which real money already requires (D-049). It is charged even while paper trading on the free feed, because the question is whether the strategy would pay for itself. On $1,000 that is 9.9% a month.
- Information only, never blocking: the chance the average trade is luck, the result without the best trade, and whether strategy settings changed during the run.
- `internal/reports/profit.go`, `GET /api/v1/performance/profit-check`, card on the Performance page. It arms nothing and changes no trading.

## D-062 Paper portfolio of the long-term picks — 2026-12-21
- Follows the monthly ranking forward with virtual money (default $1,000) next to the same money in SPY, because the 5-year backtest has survivorship bias and leaves the news score out. Started and stopped by Jason on the Long-term picks page; nothing starts it automatically.
- **Own ledger, no broker.** It is not mixed into the trading session or the Alpaca paper account, where reconciliation would halt on positions it does not know. It places no orders.
- Equal weight across the list size; empty slots stay in cash; `cost_bps` is charged on turnover; SPY pays the same rate once. A ranking trades at the first market close after it was made, never on the prices it was ranked with. New ranking after the first trading day of each month.
- Values use cost × adjusted close ÷ adjusted close on the last rebalance day from one download, so splits and dividends need no bookkeeping. Money is integer cents.
- Runs outside 8:00–17:00 New York on weekdays so its news reads never compete with trade reviews for the local AI. One successful update per day, retried every 10 minutes on failure; missed days are filled in later.
- `internal/longterm/portfolio.go`, migration 000019 (adds the key), `POST /longterm/portfolio/start|stop`.

## D-063 Rising stop — 2026-12-21
- Optional and **off by default**, so the running 30-day paper run is unchanged. Settings → Trade protection, section `protection`.
- R is the entry price minus the first stop. Once the best price since entry (the bid, or a completed bar's close) is `rising_stop_start_r` R above the entry (default 1), the stop sits `rising_stop_distance_r` R below that best price (default 1). It only moves up, in steps of at least 0.1 R because each raise replaces the stop resting at the broker. If the bid is already at or below the new stop, the position is sold at once.
- Bars that started before the stop was raised cannot trigger it. Exits after a raise are recorded as `trailing_stop`; each raise is a `stop_raised` risk event.
- Backtest it first: Compare has the variant `rising_stop` (current settings with only this rule on).

## D-064 Similar-stock limit — 2026-12-21
- Optional and **off by default**. Before an entry, the correlation of 30-minute returns over the last 15 days is compared with every stock held or being bought; above `max_correlation` (default 0.7) the entry is refused (`similar_stock`). With fewer than 60 shared returns it is refused too (fail safe). Exits are never affected. Compare variant: `limit_similar`.
- **Bug fixed on the way (not optional):** while a buy was pending, `riskState` reserved cash and exposure for it as micro-shares × price without dividing by a million, so every other entry was refused until the order finished. It now uses `money.ValueUp`. Effect on the paper run once installed: a second entry in the same minutes is judged on the real numbers.

## D-065 More realistic backtests — 2026-12-21
Applies to every backtest, including those of the autopilot and the strategy lab. Results are not comparable with runs from before (the fingerprint has a new version). The live simulation is unchanged.
- **Spread per stock** (`backtest/spread.go`): historical quotes are not stored, so the spread is estimated from the last 10 sessions of bars before the traded day (Abdi-Ranaldo close-high-low method), and used only when clearly above noise (2 standard errors, 200+ bar pairs, cap 200 bps). It can only **raise** the old flat 10 bps, like D-048: an estimate never makes a result look better. Quotes are also at least 1 cent wide. The average per stock is in the run's assumptions.
- **Splits** (`backtest/splits.go`, replaces the limitation in D-052): bars before a split's ex-date are restated in the shares of the end of the range. The split list comes from Alpaca (read-only, cached 6 hours). Without it the run continues with a warning, and an overnight halving or doubling with no known split is flagged. Price filters such as the $5 minimum see restated prices.
- **Several held-out periods**: Compare takes `folds` (1 to 4, dashboard default 3). Windows roll forward; each holds out its last `oos_pct`%, and the held-out parts follow each other without overlap. Shown: every variant per period, the total, how many periods made money, the total without the best period, and what following the pick each time would have earned. The autopilot keeps its single held-out period; its settings are untouched during the paper run.

## D-066 Review fixes for PR 8 — 2026-12-21
- **Position limit:** a pending buy takes a position slot in the risk check. Fixing its reserved value (D-064) would otherwise have let a third entry through before the first two filled.
- **Profit check:** runs without a closed trade are left out (a live dry run sends no orders), and a run below $1,000 carries its share of the market-data cost, so a $100 live run faces the same percentage as the $1,000 paper run instead of about +98% a month.
- **Compare:** warnings about the data (splits not checked, a suspicious overnight jump, missing bars) now reach the comparison, and splits are looked up once for all its replays. The autopilot reuses a failed lookup for 10 minutes so candidates are judged on the same prices.
- **Rising stop:** a bar in which the stop was raised is checked against the stop it began with. Before, it was not checked at all. A dip in that bar that only passes the newly raised stop between two checks is not simulated: bars do not show the order of prices.
- **Second review round.** Profit check: runs stopped by hand and continuous runs past 30 days count too, and SPY is read from the feed the run traded on (bars are kept per feed; real money switches to SIP). Rising stop: every raise is remembered, so a bar stored late is held to the stop in force when it began. Similar-stock limit: works with hourly bars. Long-term portfolio: a holding without prices keeps its last value, is marked, and is sold at the next rebalance. Splits: one list serves every lookup inside its symbols and dates and stays usable if Alpaca fails later; the lookup covers the regime filter's longer daily history; the autopilot fetches it before a cycle and skips the cycle if it cannot (this replaces the 10-minute rule above).
- **Third review round.** Spread estimates use regular-hours bars only. A long-term holding with no price on its last rebalance day (a reused ticker) is treated as unpriced too. A scheduled autopilot run skipped because splits could not be looked up is tried again every 10 minutes, up to 6 times. The screener refetches history that has a hole in it, not only history that is too short.
- **Fourth review round.** Stopping a run by hand saves a final snapshot, so its result includes the last exit. In a backtest, exits priced from an old bar pay at least the stock's own spread.
- **Fifth review round (optional rules only).** Switching the rising stop on, or changing it, counts prices from that moment, so it never sells a trade over an earlier peak. A stop raised before a restart is still enforced after it. The similar-stock limit compares regular hours only.
- **Sixth review round.** The settled-cash and buying-power checks count buys that are still working, and buys filled since the broker account was last read (up to 2 minutes), so two quick buys cannot spend the same money. A restart no longer resets the moment the rising stop counts from (saved as `protection.rising_since`). When the first stop cannot be read, an older bar no longer triggers a stop; the live bid still does.
- **Seventh review round.** When a buy was booked since the broker account was last read, the account is read again before the next entry, so the buy is not counted twice. A protection section sent without numbers is saved with the default numbers.
- **Eighth review round (long-term paper portfolio).** A holding with no close for 5 trading days shows "No price" and keeps its last close. A ranking is not made while the newest closes are still coming in; it is tried again later, so the portfolio is not sold to cash by mistake. An empty ranking with complete prices (every stock falls short) still means cash.
- **Ninth review round (long-term paper portfolio).** A day is valued and traded only once every holding, pick and the benchmark has its close. When one is late, that day waits and is tried again every 10 minutes; a halted or delisted stock holds it back only until the next trading day has a close. This also stops a holding being left out of the monthly ranking because its price was late.
- **Tenth review round.** The rising stop follows live quotes and bars from after the entry only, never the fallback price used while a quote is stale. With a real broker (paper or live), its latest fills are booked before the cash checks of a new entry. The long-term portfolio also notices a missing benchmark close, by comparing with the trading calendar.

## D-067 Daily strategies on free data — 2026-12-21
- **Why:** real-time data for the current strategy costs $99 a month. Alpaca's free plan serves full (SIP) history once it is 15 minutes old, so a strategy that decides on daily closes needs no paid feed.
- Three published rules, their numbers fixed before the first run, on funds only (no survivorship bias): `rotation` (3 strongest of 10 funds, main rule), `trend` (SPY above its 200-day average), `dip` (RSI2 dips). Decide at the close, trade at the next open, 10 bps each way. All results are shown, losing ones too. Code: `internal/daily`, page `#/daily`, `make daily-backtest`.
- The backtest and the paper run use the same ledger code. A day is closed for this from 17:00 New York time, so the paper run decides in the evening or, if the app was off, before 8:00; every trading day without a decision in time is counted and shown. The paper run has its own books, no broker, and never touches the 30-day session. Jason starts it with a button.
- **Result on real data (Jason's Mac, 2026-12-21; 2017-01-04 to 2026-12-18, per year / worst drop):** SPY 14.2% / 33.8%; trend 9.0% / 20.4%; rotation 8.2% / 20.7%; dip 1.2% / 16.5%. None beat SPY. The current intraday strategy on its 11 symbols, 2026-01-05 to 2026-12-18: -24.87%, 507 trades, 22% won, before any data cost; estimated trading costs are about as large as the loss. So there is no evidence yet that would justify paying for the feed.
- The comparison with the current strategy uses the longest saved backtest on exactly the configured symbols without a preset and with the strategy settings and capital in use now, and with prices for the whole range. (The first version took any run and picked one on a single stock.)

## D-068 Monthly report — 2026-12-21
- Sent once through the existing alert channels on the first morning of the next month, after 10:00 New York time: trading (all runs of the month, also after data cost), long-term portfolio and daily paper run, each next to SPY. Waits up to 4 days for late portfolio values; retried to the phone alone when ntfy fails; each report shows whether it reached the phone (migration 000022, which also adds the new kind to a saved choice of alert kinds). Alert event `monthly_report`, list and "Send this month so far" under Reports → Monthly.
- Company stock data is left out on purpose: ntfy.sh is a public push service.

## D-069 Company stock (RSU) tracker — 2026-12-21
- Vests, shares withheld, basis at the vest price, sales, holding periods, share of savings. Jason enters the data or imports a file he downloaded from Morgan Stanley at Work (CSV or XLSX; PDF is refused with a message). No login is asked for or stored, and nothing connects to his employer or brokerage. The only thing fetched is the stock's daily closing price from Alpaca.
- Import shows a plan first and saves only on confirmation. Importing again adds no duplicates, also from another kind of report (same day and shares); anything typed or corrected by hand stays. A sale within a week of the vest for the withheld number of shares is skipped as the sale for taxes. A sale soon after a vest waits until the withheld count is known, and an imported sale that was deleted stays deleted. All sheets of a workbook are read. Numbers with decimal commas are refused, not guessed.
- After a stock split the page warns that older vests must be restated; the app does not change them, because a later download may already have the new numbers. Columns are matched by name; the exact layout of Jason's own files is **not verified** yet.
- The amounts never go to the audit log, alerts or the AI. Long-term starts the day after one full year from the vest. Wash sales are not checked. Estimates, not tax advice.

## D-070 Paper portfolios picked by the owner — 2026-12-22
- Jason: "simulation for investing in different portfolios of more medium/long term stocks ... pick stocks and paper trade them as well". Up to 20 named portfolios side by side, each with its own ledger, own picks or a ready-made mix, buy and sell by hand, optional return to the mix every quarter or year, each next to SPY bought on the same day. Code: `internal/invest`, page `#/portfolios`, migration 000026 (one JSON document per portfolio).
- **Fills:** at the first official close after the order, 10 bps each way; no live quotes, so free data is enough. Sales are carried out before purchases of the same day. Dividends count as reinvested (adjusted prices). A day is processed once every stock that still trades has its close; a stock without prices for 5 trading days keeps its last value and can still be sold at it.
- A purchase or sale by hand switches off the automatic return to the mix, which would undo it (once carried out; a cancelled order does not). A holding without prices is left alone when returning to the mix.
- **Test on past prices** uses the same ledger, starts on the first day all stocks have prices, and always says that picking today's known winners flatters the result.
- Jason 2026-12-22: "Can the daily strategy include investing in the s&p 500". The rules already used SPY; a fourth paper rule `hold` (buy SPY and keep it) was added to the daily page, and a "S&P 500" mix here. `hold` is left out of the daily backtest, where it is the benchmark.
- A portfolio can run for a fixed length (Jason 2026-12-22 wants $1,000 for 30 days in the S&P 500 and $1,000 for 30 days in ARKK): after its last day it stays as it is, with its result.
- The ready-made mixes are hand-picked examples, shown as such, not advice. No broker, no real orders, no AI, nothing shared with the 30-day run.

## D-071 Buy recommendations — 2026-12-22
- Jason: "Can you have stock buy recommendations based on back testing and news as a feature". Built on the long-term ranking (D-058), not next to it: every stock in the top list is marked **Buy** or **Watch** with its reasons, first card on `#/longterm`. Research and paper trading only: no broker, and nothing feeds the 30-day run. Code: `internal/longterm/recommend.go`.
- **Pick-by-pick test:** each stock the ranking would have picked at a past month-end is bought at the next close and held 1, 3, 6 and 12 months, after costs, next to SPY and to the average stock on the same list. The list is made of today's large companies, so beating SPY proves little; beating the list average is the fair test.
- **Buy** needs all of: past picks beat SPY and the list average over 6 months, still beat the list without the single stock that helped most, at least 24 month-ends tested; the stock's own record as a past pick is not behind SPY; the local AI read its headlines and the news is good or neutral (score above -0.3, no red flag); the ranking is at most 10 days old and the test at most 45. A missing test or missing news means Watch, so a failed test or a silent AI never produces a Buy.
- **A stock without a record of its own can still be Buy** (tribunal asked, kept on purpose): fewer than 6 months in the past top list shows as "too few to judge". The evidence is the test of the whole ranking; one stock's record is a handful of overlapping months and serves only as a warning. Requiring it would favour stocks that won before.
- **Result on real prices (Jason's Mac, 2026-12-22, 5 years, 6-month holds):** average pick +12.8%, SPY +7.3%, list average +7.7%; +3.2% lead over the list without MU, the best stock. The ranking passes. But only 51% of picks beat SPY, so a few big winners make the average, and the 54 monthly starts hold only 9 separate 6-month periods.
- These rules were fixed before any run on real prices. Do not tune them to get more Buys.
- **Calls are followed forward:** every Buy is recorded and followed for 6 months from the first close after it was shown, next to SPY (key `calls`, migration 000027). This is the only test that includes the news. A list that could not be read is never overwritten.
- Stocks Jason owns (AXP) are never marked Buy; the card points to "Stocks you own".
- Once a first ranking exists it is refreshed weekly outside 8:00-17:00 New York on weekdays (switch in the page's settings); the past-price test runs again after 35 days or when the settings change, and an hour later when it failed.
- "Paper trade" opens the paper portfolio form with the stocks filled in (`#/portfolios?buy=NVDA,GE`). Nothing is bought until Jason starts it.

## D-072 Buy now, on paper and with real money — 2026-12-22
- Jason: "i want the buy now option to see the paper portfolios instantly also i want the ability to buy now with stocks once i switch to a live account".
- **Paper portfolios:** while the market is open, a purchase (also a whole new portfolio, or what is waiting for the close) can be made at the current price: the middle of bid and ask plus the usual 0.1%. It is booked as what the money would have been worth at the previous close, so later days, splits and dividends work as before, and SPY starts at its price of the same moment. Refused, with the close as the alternative, when the quote is older than 15 minutes or wider than 2%, or the price is more than 18% from the last close (possible split). Sales still happen at the close, and values are still updated in the evening.
- **Live account:** Trading page, `POST /api/v1/live/buy` and `/live/sell`, `simulation.ManualBuy`. Exists only with the live broker, so nothing by hand mixes into a paper run. Same lock as every live entry: armed, dry run, kill switch, reconciliation, stale quote, price collar, largest order, buying power, settled cash. A purchase is refused, never made smaller. The strategy's own limits (positions, trades a day, money, loss, signal, stop) do not apply to it.
- **Kept apart from the strategy** (Jason 2026-12-22: "I don't want the buy now to limit the strategy", "I don't want to share my buys with the strategy"). Stocks bought by hand use none of the strategy's slots, trades, money or similar-stock places, and have no stop, target, end-of-day or end-of-run exit. The engine's valuation (`Engine.value`) leaves them out, so snapshots, equity, performance, the profit check and the daily, weekly and drop-from-peak loss limits judge the strategy alone. A loss limit sells only the strategy's positions (`Engine.StopStrategy`). Jason chose this on two cards on 2026-12-22 ("No, only its own trades" for the daily limit, "No, strategy only" for the weekly and drop-from-peak limits). Only his own sale, an emergency stop or the kill switch pressed with "close everything" sells his stocks, so nothing cuts their losses automatically.
- **Two real-money limits**, replacing `LIVE_MAX_CAPITAL`: $1,000 for the strategy and $1,000 for his own purchases (his numbers), so up to $2,000 together. "I want it configurable in the settings": Settings → Real-money trading, `PUT /api/v1/live/limits` (bearer token), stored as `live.limits`. Raising either one disarms, and the arming phrase names both; lowering applies at once and stays armed; nothing held is sold. The gate and the guard refuse entries when the limits are above the armed ones or cannot be read. A `LIVE_MAX_CAPITAL` left in `.env` is ignored, with a warning at startup. Autopilot, AI and strategy settings cannot reach these limits.
- **Still shared, because it is one Alpaca account:** cash, buying power and settled funds; the kill switch, arming, dry run and a reconciliation halt; the order-rate breakers (4 purchases a minute, 20 orders a day). When the strategy reaches its weekly or drop-from-peak limit the kill switch goes on, so he cannot buy by hand until he releases it (he can sell). One position per stock: the strategy does not trade a stock he holds, and he cannot buy one it holds. A run with a fixed length stays open until he sells his stocks.
- Fixed amounts that do not follow the $1,000 limit (Settings → risk limits, left as they are): $500 invested by the strategy at once, $250 in one stock, $5 risk a trade, $10 loss a day. The largest single order is $500, also by hand (Settings → safeguards).
- One request id never buys twice, on paper and live; the page keeps the id when no answer came back.
- Tribunal reviewed 2f78f5b on the MacBook (2026-12-22): no P0 or P1. Of its two P2 notes, the missing stop is said in the Buy dialog and the shared position slots are gone (see above); both P3 notes are fixed. Reviewed again up to 8e07372: no P0 or P1. Two follow-ups, not fixed yet:
  - P2: the strategy's "cash available" (`Engine.value`) counts the money spent on stocks bought by hand as its own, so it can be more than the account holds. It cannot overspend: buying power and settled cash are checked on the real account.
  - P3: `SimStore.ManualSymbols` is not limited to the current account, so an old position from another run could count a purchase towards the wrong limit.

## D-073 The old name is gone from the code and the installation — 2026-12-22
- Jason renamed the GitHub repo to `gopher-capital` and asked that "any other references to the microtrader ai name are removed". GitHub redirects the old address as long as no new repo takes the old name.
- Renamed: Go module (`github.com/jhedlund79/gopher-capital/backend`), default database (`gopher-capital.db`), backup file names, launchd agents (`com.gophercapital.server`, `com.gophercapital.ollama`), log folder (`~/Library/Logs/GopherCapital`), default Keychain service, Docker volume, dashboard header, session cookie, browser storage keys and docs. The leftover merge file `docs/openapi.yaml.orig` was deleted.
- `make upgrade` moves an existing installation once, with `scripts/rename-move.sh`, after the new code is tested and built and the server is stopped. It can be run again after a failure. The server refuses to start on a new, empty `gopher-capital.db` while `microtrader.db` is still next to it. The browser copies its own saved settings on the first page load.
- Keychain: live keys that are already stored stay under their old entry, and `.env` keeps pointing to it. The move does not read or copy real-money keys. To use the new name, run `make live-keys` with `LIVE_KEYCHAIN_SERVICE=gopher-capital-alpaca-live` in `.env`.
- Kept on purpose: `mt-` in front of order ids, because the broker uses it to recognise the app's own orders and never send one twice; the old name inside the move itself (script, database check, `index.html`) and its tests; and dated notes about the past.
- `make rollback` now swaps the binary in instead of overwriting the running file.
- Tribunal reviewed f64cd1f on the MacBook (2026-12-22): no P0 or P1. Fixed after it: the dashboard sends the old header name too, because a rolled-back server only knows that one; `bin/server.prev` is kept while a move is unfinished (`data/rename-unfinished`), and `make rollback` then finishes the move with the old server; `agents-status` and `uninstall-agents` also see the old agents; `env-sync` does not add the database and Keychain names before the move; the service worker deletes only this app's caches. The old header can go once nobody needs to roll back past this change.
- Follow-up (2026-12-22, two P3 notes from the second tribunal check): `make rollback` during an unfinished move now moves the files first and swaps the server after, so an old server is never left next to a database it cannot find; and `make upgrade` clears `data/rename-unfinished` when the move is done and the server answers, also when it took longer than 60 seconds to start.

## D-074 Dashboard redesign: one home per section, subtle colour — 2026-12-22
- **Asked for by Jason (2026-12-22):** a full UI review with no sections that duplicate or overlap, and "subtle color where you feel it necessary". Accessibility features can wait. Amends D-019 (monochrome only) and the chart colours of D-029.
- **One home per section.** A section lives on one page and other pages link to it. Trading day to day: Overview, Positions & orders, Trade journal, Performance, Reports. Risk & controls holds everything that limits or stops trading (controls and kill switch, limits, market filters, safeguards, costs & fills). Real money (`#/real-money`) holds the locked live broker, its limits, readiness and the profit check. Settings keeps stocks, strategies, local AI, alerts and system. AI models is now a tab of Local AI (`#/ai-models` still works).
- **Long pages use tabs** (`components/PageTabs.tsx`). The tab is in the address (`?tab=`), so it can be linked. Tabs with forms stay mounted, so unsaved edits survive a switch.
- **Colour has one job each:** green and red for gains, losses and good or bad state; amber for "needs attention"; blue for the main line, the selected item and progress. Benchmarks are gray and dashed. Everything else stays neutral. Tokens are in `index.css`; charts read them through `lib/chartTheme.ts`. Chart colours were checked for colour blindness in light and dark.
- **Unchanged:** the real-money lock, arming, limits and every safety check. Only where they are shown, and text that names those places, changed.
- Pull requests that change the UI show before and after screenshots (Jason). These are in `docs/screenshots/ui-review/`.

## D-075 Reconciliation knows the trades of runs that have ended — 2026-12-22
- The Alpaca account outlives a run. When Jason stopped the 30-day run and started a new one the same day, the broker's order list still showed the stopped run's fills. The check only knew the current run's orders, called them trades "this app did not place" and halted new entries.
- A fill at the broker is now also accepted when an ended run (completed or stopped) recorded that same order, by its order id, with the same quantity and average price. Everything else still halts: a trade made outside the app, a stop that no run booked, a different quantity or price, and any position or open order the current run does not have.
- An ended run's order that the broker does not list is not a problem: the Alpaca paper account may have been reset since.
- The two order lists now start at the right times. The broker's list started an hour before the local one, so a known order looked unknown when it was three days old. It now starts a day earlier, because a protective stop can wait all day before it fills, and the local list starts an hour before that.
- A halt still has to be cleared by hand, and clearing re-checks first.

## D-076 One daily summary on the phone, drawn as a card — 2026-12-22
- Jason: "I want to send daily summary reports to my phone. They should be short and to the point and cover all running strategies", then "stylized like the app using shadcn and look professional".
- **One message per trading day** (alert kind `daily_summary`), replacing the one that covered only the trading run right after the close. It has the trading run, the daily paper rule, every running paper portfolio and the long-term paper portfolio: change today, change in total, value, and the trades of the run; SPY's day below. A run that ended that day is in it once more. Code: `internal/app/summary.go`, `internal/reports/summary.go`.
- **When:** from 17:00 New York time, once the daily rule and the portfolios have the day's closing prices; at 20:00 it goes out anyway and says which value is older. The long-term portfolio gets its prices after midnight, so it always shows the close before. The day sent is stored (`daily_summary.sent`), so a restart sends nothing twice. If the Mac is off all evening, that day is skipped. When ntfy does not confirm it, the text alone is tried again after 5, 10, 20, 40 and 80 minutes, then no more: if only the answer got lost, each try is another copy on the phone. When it certainly did not arrive (refused, or no connection), it is tried every 15 minutes until midnight New York time (tribunal, 2026-12-22).
- **The picture** is drawn in Go (`internal/card`, `golang.org/x/image`) with the dark theme's shadcn/ui tokens and Inter (SIL Open Font License, Latin subset). Not a screenshot of a React page: that would need a browser on the Mac at every close. If a theme token changes in `index.css`, change it in `card.go` too.
- The same numbers go along as text, for the lock screen and because ntfy.sh deletes pictures after 3 hours. A server that refuses the picture gets the text alone.
- Company stock stays out, as in D-068: ntfy.sh is a public push service, and anyone who knows the topic can read it.

## D-077 Monthly investing: a second, separate way to use real money — 2026-12-23
- **Asked for by Jason (2026-12-23, "Yes do all"):** buy an S&P 500 fund, or a mix he chooses, with a set amount each month; no $99 data feed; its own lock and spending limit; Alpaca paper first; nothing real until he arms it. Code: `internal/autoinvest`, page `#/monthly-investing`, settings keys `autoinvest.*`, no migration.
- **Its own Alpaca account.** The trading strategy's reconciliation halts on any position it did not open, so the two cannot share one. The account ids are compared, and the same account is refused; also when the check cannot be made. It does not depend on `TRADING_MODE`: the strategy can stay on paper while this uses real money.
- **One plan:** up to 10 holdings, a monthly amount, a total spending limit (what was paid for the holdings plus open buys, at most $100,000), a day (1 to 28) and on or off. It buys once a month on the first trading day on or after that day, 30 minutes after the open until 15 before the close, and catches up for 10 days, within the same month, if the Mac was off. When the month has no trading day left (the 28th on a weekend), it buys on the last one before. A purchase belongs to the calendar month it is made in, so by schedule and Buy now together a calendar month is bought once, also after the day is moved. Months before the plan was switched on, armed or moved to another day are not made up. The money goes to the holdings furthest below their share. It never sells by itself.
- **Orders:** fractional day limit orders at the ask plus 0.2%, sized so they never cost more than planned; what does not fill is tried again the next trading day, five times at most. Ids are made from month, symbol and try, and saved before sending. An order without a clear answer is looked up by its id and never sent again.
- **The lock** (`lock.go`): phrase with the monthly amount and the limit. Needs dry run off, its own live account, a plan that is on, a month already bought on Alpaca paper, the mix looked up on 10 years of past prices next to SPY, an account that holds exactly what the app bought, and the shared items: kill switch tested and off, API token, local address, phone alerts, backups. A higher amount or limit, or another mix, disarms. A restored or copied database is disarmed (marker file next to it).
- **Its profit rule differs on purpose** from the strategy's (D-061): the past-price result is shown but does not have to beat SPY, because buying SPY itself never could. Also not needed: the SIP feed, the 30-day run and the strategy's profit check, so retiring the intraday strategy changes nothing here. This is no forecast; a fund can fall for years.
- **Kill switch:** stops purchases and cancels open buys while on. It never sells these holdings and does not disarm. The strategy's loss limits do not touch the plan, except through the kill switch.
- **Differences:** when the account does not match what the app bought twice in a row, purchases stop until Jason looks and accepts (splits, dividend reinvestment, trades made at Alpaca). Dividends stay as cash and are left out of both the result and the SPY comparison.
- Tribunal reviewed 059be56 on the MacBook (2026-12-23): no P0, one P1, four P3. The P1: before the plan's day, Buy now booked the month before and the scheduled purchase still followed, twice the amount in one month. Fixed with the calendar-month rule above and a test over six months of days and Buy now presses. Also fixed: an order Alpaca calls "stopped" or "suspended" is no longer treated as finished; a missing shared readiness item is an error; a lowered amount or new mix stops the rest of a purchase that is being sent; a wrong comment. The limit is on what is invested at one time, so selling makes room again. Re-check of 8ef2044: all fixed, one new P3, also fixed: an open order now hides a difference only for its own symbol, not for every holding. Follow-up, not changed here because the 30-day run uses it: `alpacapaper/broker.go` `mapStatus` also takes "stopped" and "suspended" as cancelled.
- The daily phone summary has it as one line, marked "real money" when live. The monthly report does not cover it.
- **Buy now buys only what is on the screen (2026-12-23).** Jason chose the S&P 500, saved, pressed Buy now on paper and got VTI and VXUS. The log shows both mixes saved within seconds, the three-fund mix last. The page saved each time once and by itself never saves; but after every save the form was rebuilt, the dropdown fell back to "My own mix" and the confirmation vanished, so a good save looked failed, and Buy now did not say what it would buy. How the second mix got chosen cannot be proven. Now the dropdown keeps its name, the page states what is saved, Buy now is off while the form differs, its dialog lists every fund and amount, and `POST /buy` and `/arm` carry the mix that was shown and are refused when another one is saved.
- **The limit counted a fill twice (2026-12-23).** An order that had just filled counted as a holding at Alpaca and as an open order in the app's book, so BND was skipped. `room()` now books open orders first, then takes the higher of the two costs for each holding, so a late position list cannot loosen the limit. A skipped fund shows its reason in the table and is logged.
- After a change the page shows what the server answered until a refresh succeeds, so a failed refresh no longer calls a saved plan unsaved. When the next month no longer fits in the total limit, the page says so instead of naming a next purchase (both from tribunal's review of 790e9e2, which found nothing more serious).
- The form calls the limit "Total limit" and warns when it covers one month only: Jason had read it as a monthly limit.

## D-078 Scoreboard against the S&P 500 — 2026-12-23
- Jason said yes to it on 2026-12-23. First tab of Performance (`#/performance`, `GET /api/v1/scoreboard`); the page's old content is the tab "Trading run" (`?tab=run`). No new page, because Performance is where results live (D-074). Code: `internal/scoreboard` (arithmetic only), `internal/app/scoreboard.go`, `internal/reports/curve.go`. Reads only; no migration.
- **Two tables, never mixed:** runs going forward (trading runs, paper portfolios, the daily paper rule, the long-term paper portfolio) and saved tests on past prices (daily rules, the current strategy's longest backtest, the long-term ranking). Trading runs that ended within 5 trading days are left out and counted on the page.
- **After costs** means what the profit check means (D-061): the trading strategy also carries its share of the $99 a month for market data. The result without it is shown below the number.
- **Luck:** a one-sided t-test on the daily (weekly for the daily rules and the current strategy's backtest) log return over SPY's. Their sum is exactly the final lead, so the chance, the gray range and the verdict cannot disagree. Below 5% luck no longer explains the result. Fewer than 15 returns are not judged; a 30-day run has about 20.
- When several strategies are compared, the best one looks good by chance more often. The headline corrects for that (Sidak); the single rows do not.
- The long-term test can never be called better than luck: it picks from today's large companies. A run that holds SPY itself is shown as the same as the S&P 500.
- The page always says that 30 days is too short to prove a strategy works. It arms nothing and does not feed the profit check or the readiness list.
- Tests that were never run are named below the table with a link to where they run (tribunal, 3ee2442), so a missing strategy is never silent.
- Known limits: trading runs use SPY's stored prices without dividends (as in D-061); the t-test treats days as independent; strategies made in the Strategy lab are not listed until they trade in a run.

## D-079 Backtest without trading costs — 2026-12-23
- Jason approved a test of whether the intraday strategy earns anything before costs, and retiring it if it still loses. `make backtest NOCOSTS=1 ...` replays the same stored prices and settings twice, with costs and without, and prints both with the average trade in basis points.
- **Without costs** means bid = ask = the last completed bar close, no slippage, commission or fees, fills rounded to the nearest cent. Amounts still round to whole cents (at most 2 cents a trade). Stops, risk limits, signals and timing are unchanged. The trades can still differ from the run with costs, because prices, sizes and the daily loss limit follow the account.
- **How to read it, fixed before the first real run:** a loss or break-even means no edge; a gain within two standard errors of zero is not proven; a larger gain is an edge before costs, which still has to exceed the costs. Fewer than 30 trades is no answer.
- **Cannot reach paper or live trading:** the switch is `backtest.Config.NoCosts`, not a setting, an environment variable or an API field. The engine refuses it on any market except a replay without costs, and with an outside broker. The runs are never saved, so the dashboard, the daily comparison (D-067) and the autopilot never see them.
- Runs with costs give the same results and fingerprints as before.
- **Result on real prices (Jason's Mac, 2026-12-23; 11 symbols, 2026-01-05 to 2026-12-18, SIP bars, momentum):** with costs -24.87%, 507 trades, 22% won, average trade -19.7 bps (standard error 2.8), which reproduces D-067. Without costs +1.23%, 507 trades, 36% won, average trade +0.9 bps (standard error 2.7): **not proven**. Holding the same 11 symbols made +12.80%. Costs were about 20 bps a round trip (10 bps spread, 5 bps slippage each way). That is cautious for such liquid stocks, but at a quarter of it the average trade would still lose. SPY's daily prices from before January must be in the database (`FETCH=1`), or the market filter starts as neutral and the numbers differ.
- **Jason retired the intraday momentum strategy on 2026-12-23** after seeing this result: no more development, never real money, and the paper run finishes on 2027-01-21. In code (`internal/strategy/retired.go`): with the live broker the engine refuses its entries, whatever the settings; a run with its trades cannot pass the profit check, so it cannot help unlock real money; the autopilot no longer tunes it or offers it to its candidate sources; Settings marks it as retired. Paper trading, backtests, exits and purchases by hand work as before. It stays switched on, because the paper run needs it. The opening-range strategy is off, was not part of this test and is not retired. The check goes by strategy ID, so a new Strategy lab rule with similar logic would not be caught.
- **Consequence:** the current paper run can no longer meet the profit check. The D-057 lock stays shut, for purchases by hand on the live account too, until a later run of at least 30 days without momentum trades passes. Switch momentum off before that run.

## D-080 Sale planner for company stock — 2026-12-23
- **Asked for by Jason (2026-12-23, "Yes do all"):** compare keeping vested AXP shares with moving them into an index fund, including estimated tax. It is the second tab of Company stock (`#/rsu?tab=plan`). It only calculates: no order, no broker, no server call.
- **Calculated in the browser** (`frontend/src/lib/rsuPlan.ts`), from the vests the page already has. Tax rates and growth rates are kept in this browser's local storage, not in SQLite: they are private, only used by this form, and would otherwise be in every backup. The cost is that another browser starts empty.
- **Rates are inputs, never guessed.** No tax result appears until the federal long-term rate, the income bracket and the 3.8% tax are chosen. State rates are two numbers because some states tax long-term gains less. The page lists the published income limits for 2026 (Rev. Proc. 2025-32) and 2027 (Rev. Proc. 2026-35); add each new year to `LONG_TERM_LIMITS`.
- **Tax rules used:** short-term and long-term results are netted, and what is left is taxed at the rate of the side it came from (IRS Topic 409). The 3.8% tax is on the whole net gain when switched on (Topic 559; the real tax can be on less). A loss is treated as postponed and left out of the tax when another vest within 30 days before or after still has shares left after the plan, also when only part of the loss would be (Publication 550, Wash Sales, example 2: a stock award counts). The unsold rest of the same vest does not count (Rev. Rul. 56-602). Losses the sale can't use are shown, and in the comparison they count against the fund's gain at the end.
- **Comparison:** both choices are sold at the end at the long-term rate, growth with dividends reinvested, tax on dividends left out for both. Both growth rates start at 7%, so the app favours neither. The main answer is the break-even: how much the stock may grow before keeping it wins.
- For short-term gains it shows what waiting for the long-term date would save and the price fall that would cancel it. It never says to buy, hold or sell.

## D-081 Price check in reconciliation allows for whole-cent rounding — 2026-12-23
- A 0.34239-share META buy at $729.758 blocked new buys on Jason's Mac at 17:19 UTC. The local book works in whole cents, so it had $249.87 for it, which is $729.78 a share. The check allowed 1 cent a share, however small the order.
- The two averages may now differ by 2 cents a share plus 2 cents for the whole order, compared with the broker's exact price. The local book rounds the price once or twice and the amount up to twice, which adds up to that.
- Real differences still block: 3 cents a share on 100 shares, 10 cents a share on a third of a share, any difference in quantity, and unknown trades. An unreadable broker price now blocks instead of counting as a match. The separate cash comparison (D-045) is unchanged.

## D-082 Several monthly plans — 2026-12-23
- **Asked for by Jason (2026-12-23, "does it allow multiple plans or can you change it to allow that").** Up to 10 plans in the one Alpaca account of D-077, each with its own name, mix, amount, day and switch. Everything in D-077 holds for each plan; this changes only what follows. Code: `internal/autoinvest/plans.go`, settings key `autoinvest.plans`, no migration.
- **One total limit for all plans**, checked before a purchase starts and again before every order, against everything the account holds and has on order. What another plan still has to buy this month counts too. The plans that are on must together fit in one month of the limit. Plans buy in the order they were made.
- **The lock is as strict as before.** The phrase names the monthly total of all plans, paused ones too, and the total limit; the dialog lists the plans, and the server refuses when they are not the saved ones. It covers each plan with its mix and amount, so a new plan (also a paused one), another mix, a higher amount in one plan while another gets less, or a higher limit disarms. A lock from before this change covers nothing. Nothing about live mode or dry run changed.
- **Holdings belong to a plan.** Two plans can hold the same fund; Alpaca has one position, and the app compares the sum. Each mix is kept with its own holdings only. *Sell* sells one plan's shares and pauses that plan, and waits while another plan has an open order for the same fund, because Alpaca refuses both directions at once. After *Use the account as it is* a position is divided by the shares each plan had. A plan that holds nothing can be removed; its number is never used again.
- **Order ids** are now `gc-monthly-<book>-<month>-p<plan>-<symbol>-<try>`. The book number is made once and saved with the book: random for a new book, and for one with a past taken from its account and first order, so every older copy gets the same. To start a book over, remove its whole settings key. It then gets new ids, so it never meets its old orders at Alpaca (the paper book was reset by hand on 2026-12-23, and buying VTI again in December would have booked the old order). A retry, or an older copy of the same book, still asks for the same id and is refused. A backup can also miss a purchase whose id was of another kind or another plan. The comparison then stops purchases, and *Use the account as it is* counts this month as bought for every plan when the account has paid more for any fund than the book knew (by over $1): the plan that bought it can have had another mix. That also happens after a reinvested dividend or shares bought by hand; the dialog says so. A stock split does not count as that.
- **Upgrade:** the saved plan becomes plan 1, with its limit as the total limit. Holdings that the saved plan does not buy get a plan of their own, paused, with their purchases. In Jason's paper account that is the SPY bought on 2026-12-23, while the three-fund mix was saved after it. Plans and book are saved together, once. The old key is emptied: an older version then has no plan and buys nothing.
- **Back to an older version and up again:** the older version drops the plan numbers when it saves the book. At the next upgrade they are put back from the order ids; purchases follow their orders, and holdings what each plan's orders bought. What the older version bought itself goes to the plan with the same funds, or to none. When a purchase of the current month has no number, the month counts as bought for every plan. If anything was ever bought, every plan comes back paused, with an alert, and has to be switched on again. A plan entered in the older version is ignored.
- Tribunal's review of 2fedb78 found no P0 or P1 and two P2, both about a month bought twice: after going back and up again, and after a restored backup followed by *Use the account as it is*. The rules above fix them. The re-check of 7e660b7 found four P3 (other mixes after a backup or rollback, a closed month without funds, the wording of the dialog), all fixed.
- The page keeps a server's answer to a change only until the next refresh succeeds (P3 from the review of PR 29).
- Not done: a result against SPY per plan. The comparison, the chart and the phone summary cover the account.

## D-083 A far-away bid does not trigger a stop — 2026-12-23
- All three stop exits so far (NVDA 2026-12-21, MSFT 2026-12-22, META 2026-12-23) were sold above their stop. The IEX quote at that minute had a bid 0.8% to 1% below the ask (META: 723.05 / 730.15, stop 727.67, sold at 729.46). The stored bars of NVDA and META never came near the stop; MSFT was held for two seconds, too short for a bar, and sold 1.60 above it.
- When the spread of the live quote is over 0.5% of the bid and the ask is still above the stop, the bid alone no longer triggers a stop. This changes D-025's "stops are checked against the bid" for such quotes only. A rising stop (D-063) neither sells nor moves up on such a quote; it waits for a normal one.
- A real fall is still caught: by the stop resting at Alpaca, by the low of the next completed bar, and by the quote once the ask reaches the stop too or the spread is normal. Without a stop at the broker, that can be up to one bar (5 minutes) later than before.
- Not changed: strategy settings, risk limits, and the value of open positions, which still uses the bid. A far-away bid can therefore still make the day's loss look larger for a minute.
- Tribunal review (2026-12-24): no P0 or P1. P2, open: the valuation above. P3, accepted: backtests follow the same rule, so results for stocks with a usual spread over 0.5% can shift slightly.
