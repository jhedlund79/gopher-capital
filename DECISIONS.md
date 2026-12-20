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
