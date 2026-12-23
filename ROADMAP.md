# ROADMAP

Status key: ⬜ not started · 🟨 in progress · ✅ done. Full detail per phase: `PROJECT.md` §16.

| # | Phase | Status | Depends on | Acceptance criteria |
|---|---|---|---|---|
| 1 | Foundation | ✅ (awaiting review) | — | App starts locally, connects to SQLite, serves `/api/v1/health`, has documented dev instructions |
| 2 | Market Data (Alpaca) | ✅ (real-API check pending: `make market-check`) | 1 | Reliably retrieves and stores market data; detects stale/incomplete data |
| 3 | Strategy and Scanner | ✅ | 2 | Scanner generates repeatable, testable signals without AI |
| 4 | Local AI (Ollama) | ✅ | 3 | Local model analyzes candidates; validated structured recommendations; no cloud inference |
| 5 | Risk and Simulation Engine | ✅ | 3, 4 | Autonomous complete simulated cycle on $1,000; all risk limits enforced; restart-safe |
| 6 | Dashboard | ✅ | 5 | Monitor and control the simulation from the local dashboard |
| 7 | Backtesting | ✅ | 3, 5 | Reproducible historical results including execution assumptions |
| 8 | 30-Day Autonomous Simulation (on Alpaca paper, D-050) | 🟡 | 5, 6 | 30 calendar days, auditable history, final report |
| 9 | Paper-Trading Evaluation | ⬜ | 8 | Only after simulation review; live trading stays disabled |
| 9a | Production readiness (local, unattended) | ✅ | 5, 6 | Must-haves 1–11 from the readiness review built (D-043–D-049): heartbeat, phone kill switch, Mac self-check, loss limits, safe upgrades, broker stops, fill/cash reconciliation, continuous sessions, autopilot approval rules, fill calibration, cash account + SIP readiness. Nice-to-haves D-051–D-056 also done |
| 9b | Long-term picks (research only) | ✅ (real check on Jason's Mac pending) | 2, 4 | Monthly top-10 large-cap ranking from adjusted daily prices + local-AI news read, AXP always ranked, monthly-rebalance backtest vs SPY with caveats; never places orders (D-058) |
| 9c | Profit and safety features | ✅ (install pending) | 7, 9b | Profit check before real money, long-term paper portfolio, rising stop, similar-stock limit, realistic backtests (D-061–D-065) |
| 9d | Daily strategies, monthly report, company stock tracker | ✅ (install pending) | 9b, 9c | Free-data daily rules backtested on real prices (none beat SPY), paper run, monthly phone report, RSU tracker with file import (D-067–D-069) |
| 9e | Paper portfolios picked by the owner | ✅ (install pending) | 9b | Several named portfolios with own picks or ready-made mixes, orders at the next close, look back on past prices, each next to SPY (D-070) |
| 9f | Buy recommendations | ✅ (install pending) | 9b, 9e | Buy or Watch per top stock from a pick-by-pick past-price test and AI-read news, every Buy followed forward next to SPY, one click to a paper portfolio (D-071) |
| 9g | Monthly investing | 🟡 (built and installed on paper; several plans (D-082) wait for tribunal and merge) | 9e | Buys a fund or mix every month in its own Alpaca account, own lock and spending limit, paper first (D-077) |
| 9h | Company stock sale planner | ✅ (install pending) | 9d | Estimated tax on selling vested shares, what waiting for the long-term rate saves, and keeping them next to an index fund with the break-even growth (D-080) |
| 10 | Autonomous Live Trading | 🟡 | 9 + Jason's explicit authorization | Locked live broker built (D-057): live-only client, Keychain keys, arming, capital cap, dry run. Enabling and arming are Jason's steps after the paper soak |

## Phase 1 milestones

| Milestone | Status |
|---|---|
| 1.1 Handoff docs (CLAUDE, PROJECT, ROADMAP, PROGRESS, DECISIONS, NEXT_SESSION) | ✅ |
| 1.2 Go module, config, logging | ✅ |
| 1.3 SQLite + migrations (settings, audit events, simulation sessions) | ✅ |
| 1.4 HTTP server, `/api/v1/health`, token middleware, OpenAPI stub | ✅ |
| 1.5 React + TS + Tailwind frontend showing health | ✅ |
| 1.6 Docker Compose, Makefile, README dev instructions | ✅ |
| 1.7 Tests green (Go + Vitest), end-to-end local verification | ✅ |

## Phase 2 milestones

| Milestone | Status |
|---|---|
| 2.1 Market data migration | ✅ |
| 2.2 Market types, calendar, validation | ✅ |
| 2.3 Read-only Alpaca client | ✅ |
| 2.4 sqlc + market data storage + sync/cache service | ✅ |
| 2.5 Config + app wiring | ✅ |
| 2.6 Market API endpoints + background poller | ✅ |
| 2.7 `make market-check` real-API verification command | ✅ |
| 2.8 Dashboard: shadcn/ui monochrome theme + market status panel | ✅ |

## Phase 3 milestones

| Milestone | Status |
|---|---|
| 3.1 Indicators | ✅ |
| 3.2 Strategy/signal tables | ✅ |
| 3.3 Momentum strategy + params manager | ✅ |
| 3.4 Scanner | ✅ |
| 3.5 Strategy/signal/scanner API | ✅ |
| 3.6 Dashboard scanner card + OpenAPI | ✅ |

## Phase 4 milestones

| Milestone | Status |
|---|---|
| 4.1 Ollama client + strict recommendation validation | ✅ |
| 4.2 AI tables (model_configurations, ai_analyses) | ✅ |
| 4.3 Versioned prompt builder | ✅ |
| 4.4 Signal review, advisory/gate modes (fail safe) | ✅ |
| 4.5 AI API + dashboard AI card + `make ai-check` | ✅ (real-model run pending on Jason's Mac) |

## Phase 5 milestones

| Milestone | Status |
|---|---|
| 5.1 Money in cents, Broker interface, simulation tables, simulated broker | ✅ |
| 5.2 Risk engine (limits, sizing, explainable checks) | ✅ |
| 5.3 Autonomous engine (entries, exits, daily loss halt, snapshots, restart recovery) | ✅ |
| 5.4 Config, app wiring, simulation API, `make sim-*` | ✅ |
| 5.5 Dashboard simulation card | ✅ |

## Phase 6 milestones

| Milestone | Status |
|---|---|
| 6.1 Sidebar app shell and pages | ✅ |
| 6.2 Overview KPIs + equity chart | ✅ |
| 6.3 Positions / orders / trades / fills | ✅ |
| 6.4 Candlestick chart with signals and fills | ✅ |
| 6.5 Simulation controls | ✅ |
| 6.6 Playwright smoke tests | ✅ |

## Phase 7 milestones

| Milestone | Status |
|---|---|
| 7.1 Replay engine (same strategy, risk, broker; no look-ahead) | ✅ |
| 7.2 Metrics + equity curve, deterministic fingerprint | ✅ |
| 7.3 Saved runs + API (/api/v1/backtests) | ✅ |
| 7.4 `make backtest` CLI (optional history download) | ✅ |
| 7.5 Dashboard Backtesting page | ✅ |
