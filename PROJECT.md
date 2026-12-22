<!-- Authoritative product requirements and implementation plan. Source: Jason's plan v1.1 (2026-12-20). Change only when Jason changes the plan; record why in DECISIONS.md. -->

# Gopher Capital
## Product Requirements, Architecture & Implementation Plan
**Version 1.1 — Autonomous Local Simulation Edition**

## 1. Product Vision

Build Gopher Capital, a locally hosted, AI-assisted and fully autonomous stock-trading application.

The system will use local AI models wherever practical, run on an Apple Silicon MacBook with 32GB unified memory, and use a Go modular monolith backend with a React dashboard.

The initial objective is to operate a completely autonomous simulated trading account with **$1,000 in virtual capital for 30 calendar days**.

The application must independently identify opportunities, analyze stocks, make trading decisions, simulate order execution, manage positions, and report performance without requiring the user to approve individual trades.

No real-money trading is permitted during this initial phase.

## 2. Core Requirements

- Local-first architecture.
- Local AI inference through Ollama.
- Configurable local AI models, initially evaluating Qwen and potentially Kimi-compatible models.
- Go backend using a modular monolith architecture.
- React + TypeScript dashboard.
- SQLite database.
- Alpaca market data integration.
- Locally implemented simulated brokerage and execution engine.
- Fully autonomous simulated trading.
- $1,000 virtual starting capital.
- 30-calendar-day forward simulation.
- Historical backtesting capabilities.
- Detailed audit logging and performance reporting.
- Live brokerage execution disabled by default and excluded from the initial simulation phase.
- Minimize ongoing expenses and avoid paid cloud AI services wherever possible.

## 3. Technology Stack

| Component | Technology |
|---|---|
| Backend | Go |
| Architecture | Modular monolith |
| Frontend | React + TypeScript |
| UI | Tailwind CSS + shadcn/ui |
| Charts | Lightweight Charts |
| AI runtime | Ollama |
| Initial AI model | Configurable Qwen model |
| Additional model evaluation | Kimi-compatible local models |
| Database | SQLite |
| Database access | sqlc |
| Migrations | golang-migrate |
| Market data | Alpaca API |
| Simulated brokerage | Native Go implementation |
| API | REST + OpenAPI |
| Local deployment | Docker Compose |
| Testing | Go testing, Vitest, Playwright |

Run Ollama natively on macOS where practical to take advantage of Apple Silicon acceleration. Do not assume a particular model tag exists. Verify model availability, memory requirements, and licensing before installation.

The system must work without cloud-hosted LLM inference.

## 4. Architecture

Use a modular monolith with clean interfaces and clear separation of responsibilities.

Suggested package structure:

```text
/backend
  /cmd
    /server
    /worker
  /internal
    /domain
    /market
    /strategy
    /indicators
    /ai
    /risk
    /broker
    /simulation
    /execution
    /portfolio
    /backtest
    /storage
    /api
    /scheduler
    /app
/frontend
  /src
    /components
    /pages
    /features
    /hooks
    /services
    /types
/docs
/scripts
```

Create interfaces for:

- AI providers
- Market data providers
- Trading strategies
- Broker implementations
- Simulated execution
- Portfolio management

Keep integrations replaceable.

The simulated broker must be independent of Alpaca. Alpaca supplies market data initially; the local simulator manages virtual cash, positions, orders, fills, and portfolio accounting.

The brokerage interface should allow future integration with Alpaca paper trading without redesigning the application.

## 5. Local AI Requirements

Use Ollama for all initial AI inference.

The AI model is an analytical component, not the authority for risk or execution.

Responsibilities:

- Analyze market conditions.
- Review candidate stocks.
- Interpret technical indicators.
- Evaluate momentum and volume.
- Identify potential risks.
- Provide confidence scores.
- Recommend buy, sell, hold, or no-action decisions.
- Explain its reasoning in structured output.

Require structured JSON responses.

Example:

```json
{
  "symbol": "AAPL",
  "action": "BUY",
  "confidence": 0.78,
  "reasoning": "Positive momentum with elevated relative volume.",
  "risk_flags": [],
  "suggested_holding_period": "intraday"
}
```

The application must validate all model output.

Rules:

- AI cannot directly submit orders.
- AI cannot change risk limits.
- AI cannot change account balances.
- AI cannot access brokerage credentials.
- AI cannot override deterministic strategy or risk decisions.
- Invalid or unavailable AI responses must fail safely.
- Record model name, version, prompt version, response, and timestamp for every analysis.

Implement model configuration so models can be changed without modifying strategy or execution code.

Evaluate models based on response quality, latency, memory consumption, consistency, and usefulness in actual simulation results.

## 6. Autonomous Simulation — First 30 Days

This is the primary initial product milestone.

### Simulation account

- Starting virtual capital: $1,000.
- Duration: 30 calendar days.
- No real-money trades.
- No live brokerage execution.
- No user approval required for individual simulated trades.
- Trading decisions occur automatically during eligible market sessions.

The application should use live market data where available and maintain a forward-running simulation. This is different from running a historical backtest.

Weekends and market holidays count toward the 30-day period, but trading only occurs during eligible market sessions.

### Autonomous trading workflow

The system must independently:

1. Retrieve current market data.
2. Scan the configured stock and ETF universe.
3. Calculate technical indicators.
4. Identify qualifying candidates.
5. Request analysis from the local AI model.
6. Validate AI recommendations.
7. Apply deterministic strategy rules.
8. Apply risk management rules.
9. Simulate eligible orders.
10. Simulate fills and trading costs.
11. Monitor open positions.
12. Execute simulated exits.
13. Update cash, positions, and portfolio value.
14. Log all decisions and outcomes.
15. Repeat automatically throughout the trading session.

The application should recover safely after a restart and continue the simulation without duplicating orders or losing account state.

### Initial trading strategy

Start with intraday momentum trading.

Initial parameters:

- Five-minute candles.
- Liquid US stocks and ETFs.
- RSI (14).
- EMA (9).
- EMA (21).
- VWAP.
- Relative volume.
- ATR.
- Price momentum.

The strategy must be configurable and should not assume these indicators or parameters are profitable.

### Initial risk limits

| Setting | Initial value |
|---|---:|
| Virtual starting capital | $1,000 |
| Maximum open positions | 2 |
| Maximum total exposure | $500 |
| Planned risk per trade | $3–$5 |
| Daily loss shutdown | $10 |
| Maximum trades per day | 3 |
| Leverage | Disabled |
| Short selling | Disabled |
| Options | Disabled |

These are preliminary experimental guardrails, not optimized settings.

Risk controls must include:

- Maximum position size.
- Maximum total exposure.
- Maximum daily loss.
- Maximum trade count.
- Duplicate-order prevention.
- Buying-power validation.
- Position and order reconciliation.
- Emergency simulation shutdown.
- Protection against stale market data.
- Protection against invalid AI output.

The daily loss shutdown must prevent new entries and apply a clearly defined position-management policy. It must not silently abandon open positions.

## 7. Simulated Brokerage and Execution Engine

Build this before implementing any live trading functionality.

The simulator must support:

- Virtual cash balance.
- Buy and sell orders.
- Market and limit order simulation.
- Partial fills where appropriate.
- Order rejection.
- Order cancellation.
- Open positions.
- Realized and unrealized profit/loss.
- Buying power.
- Transaction cost modeling.
- Bid/ask spread modeling.
- Slippage modeling.
- Order history.
- Trade history.

Do not assume every order fills at the last traded price.

Use available quote and trade data to model execution realistically. If required data is unavailable, document the limitation and use a conservative configurable assumption.

Every simulated order must have a unique identifier and an auditable lifecycle.

The simulator must persist state in SQLite so restarting the application does not reset the virtual account.

## 8. Market Data

Use Alpaca as the initial market data provider.

Important requirements:

- Verify current API access and market-data subscription limitations.
- Account for potential IEX-only coverage on free market-data tiers.
- Clearly identify the feed used in every simulation.
- Detect stale or missing data.
- Prevent trading based on incomplete or invalid candles.
- Record timestamps and data-source metadata.
- Handle market hours, holidays, and early closures.

Market-data limitations must be visible in the dashboard and final performance report.

## 9. SQLite Database

Create migrations for:

- accounts
- symbols
- market_bars
- market_quotes
- strategies
- strategy_parameters
- signals
- ai_analyses
- orders
- fills
- trades
- positions
- portfolio_snapshots
- risk_events
- application_settings
- audit_events
- simulation_sessions
- model_configurations

Use appropriate indexes, foreign keys, and timestamps.

Store enough information to reproduce and investigate every trading decision.

## 10. REST API

Use `/api/v1` as the API prefix.

Initial endpoint groups:

- `/account`
- `/portfolio`
- `/market`
- `/scanner`
- `/signals`
- `/ai`
- `/orders`
- `/positions`
- `/trades`
- `/strategies`
- `/simulation`
- `/backtest`
- `/performance`
- `/risk`
- `/settings`
- `/health`

Include OpenAPI documentation.

Protect state-changing endpoints and bind to localhost by default.

## 11. Dashboard

Build a complete React dashboard.

Required pages:

### Overview
- Account value.
- Available cash.
- Invested capital.
- Daily profit/loss.
- Total profit/loss.
- Active positions.
- Trading status.

### Autonomous Simulation
- Simulation status.
- Start date.
- Elapsed calendar days.
- Remaining days.
- Starting balance.
- Current portfolio value.
- Autonomous trading activity.
- Current risk limits.
- Daily shutdown status.

### Market Scanner
- Symbols scanned.
- Momentum candidates.
- Volume changes.
- Indicator values.
- AI analysis.

### Positions
- Open positions.
- Entry price.
- Current price.
- Quantity.
- Unrealized profit/loss.
- Exit criteria.

### Orders and Trades
- Pending orders.
- Completed orders.
- Rejected orders.
- Simulated fills.
- Trade history.

### AI Analysis
- Model in use.
- Analysis history.
- Confidence.
- Recommendations.
- Reasoning.
- Model response errors.

### Backtesting
- Historical strategy results.
- Drawdown.
- Returns.
- Trade statistics.
- Strategy comparisons.

### Performance
- Account equity curve.
- Daily returns.
- Win rate.
- Average gain/loss.
- Profit factor.
- Maximum drawdown.
- Trading costs.

### Settings
- AI model configuration.
- Strategy configuration.
- Risk limits.
- Market data settings.
- Simulation controls.

The dashboard must clearly distinguish simulation results from any future paper or live brokerage account.

## 12. Backtesting and Strategy Validation

Build a historical backtesting engine.

Requirements:

- No look-ahead bias.
- No survivorship-bias assumptions where avoidable.
- Realistic execution modeling.
- Spread and slippage.
- Transaction costs.
- Partial fills where relevant.
- Out-of-sample testing.
- Walk-forward validation.
- Strategy parameter comparisons.

Compare:

1. Strategy without AI.
2. Strategy with AI analysis.
3. Different local AI models.
4. Different strategy configurations.

Do not optimize parameters against the same data used to report final performance.

## 13. Thirty-Day Performance Report

At the end of the initial autonomous simulation, automatically generate a report covering:

- Starting capital.
- Ending account value.
- Net return.
- Realized profit/loss.
- Unrealized profit/loss.
- Number of trades.
- Winning and losing trades.
- Win rate.
- Average winning trade.
- Average losing trade.
- Profit factor.
- Maximum drawdown.
- Daily performance.
- Trading costs.
- Estimated slippage.
- Best and worst trades.
- Strategy performance.
- AI model performance.
- Rejected trades.
- Risk shutdown events.
- Market-data quality and limitations.

Include a comparison between AI-assisted and non-AI strategy performance.

Do not characterize a profitable 30-day result as proof of long-term profitability.

## 14. Security and Reliability

- Store secrets in environment variables or a secure local secrets store.
- Never commit API keys.
- Never expose credentials to the frontend or AI model.
- Bind locally by default.
- Authenticate state-changing API operations.
- Validate all external inputs.
- Log security-relevant events.
- Persist simulation state.
- Recover safely after unexpected shutdowns.
- Never duplicate orders after an uncertain operation.
- Include automated tests for risk limits and execution behavior.

Live trading must remain disabled by default and must not be enabled automatically by configuration migration, model output, or a restart.

## 15. Subscription-Aware Development and Pause/Resume Protocol

**This is a mandatory requirement because development will be performed using a Claude subscription with limited usage.**

Claude Code must organize work so the project can be paused at any time and resumed in a future session without losing context.

### Persistent project documentation

Create and maintain these files at the repository root:

**`CLAUDE.md`**

Permanent instructions for Claude Code, including:

- Product objectives.
- Technology decisions.
- Architecture.
- Coding conventions.
- Security requirements.
- Testing requirements.
- Autonomous simulation rules.
- Instructions for resuming work.

**`PROJECT.md`**

The authoritative product requirements and implementation plan.

**`ROADMAP.md`**

All development phases, milestones, dependencies, and acceptance criteria.

**`PROGRESS.md`**

The current development state, including:

- Current phase.
- Completed tasks.
- Tasks in progress.
- Remaining tasks.
- Known bugs.
- Decisions made.
- Files created or modified.
- Latest test results.
- Exact next task.

**`DECISIONS.md`**

A permanent record of architecture decisions, trade-offs, and reasons for choosing them.

**`NEXT_SESSION.md`**

A short, immediately usable handoff document for the next Claude Code session.

### Checkpoint rules

After completing each meaningful task:

1. Update `PROGRESS.md`.
2. Update `ROADMAP.md` if milestone status changes.
3. Update `NEXT_SESSION.md`.
4. Record important decisions in `DECISIONS.md`.
5. Run relevant tests.
6. Record test results and known failures.
7. Ensure all completed work is saved to the working tree.
8. Commit completed milestones to Git when appropriate.

Never leave the only copy of important work in conversation context.

### When usage limits are approaching

Claude Code must proactively prepare to stop rather than waiting for its context or usage to run out.

Before stopping:

1. Finish the current safe operation.
2. Do not begin a large new task.
3. Save all modified files.
4. Run relevant tests if practical.
5. Record completed work.
6. Record incomplete work and its exact status.
7. Identify the next single task.
8. Update `NEXT_SESSION.md`.
9. Provide the user with a short resume instruction.

Do not discard work simply because the session is ending.

If a usage limit is reached unexpectedly, the project must still be recoverable from its saved files and Git history.

### Resume protocol

At the beginning of every new Claude Code session:

1. Read `CLAUDE.md`.
2. Read `PROJECT.md`.
3. Read `ROADMAP.md`.
4. Read `PROGRESS.md`.
5. Read `DECISIONS.md`.
6. Read `NEXT_SESSION.md`.
7. Inspect Git status and recent commits.
8. Inspect the relevant code and tests.
9. Confirm the current project state.
10. Continue from the next unfinished task.

Do not restart the project, regenerate completed files, or repeat completed phases.

If the saved documentation conflicts with the actual code, inspect the code and tests, resolve the discrepancy, and update the documentation before continuing.

### Small-task development approach

Break implementation into small, independently testable tasks.

Prefer tasks that can be completed in one Claude session.

Do not attempt to implement an entire phase in one oversized operation.

Avoid unnecessary context consumption by:

- Reading only relevant files.
- Avoiding repeated explanations of existing architecture.
- Reusing established interfaces.
- Maintaining concise documentation.
- Running targeted tests before broad test suites.
- Avoiding repeated rewrites of completed components.

### Required handoff format

At the end of each session, provide:

```text
GOPHER CAPITAL SESSION HANDOFF

Current phase:
Completed:
In progress:
Remaining:
Files changed:
Tests passed:
Tests failed:
Known issues:
Next exact task:

Resume instructions:
Read CLAUDE.md and NEXT_SESSION.md,
verify repository state, then continue
with the next unfinished task.
```

The user must be able to close Claude Code, wait until subscription usage resets, reopen the project, and continue without manually reconstructing the conversation.

Do not assume Claude subscription limits can be bypassed. The purpose of this protocol is to preserve work and context between legitimate usage windows.

## 16. Development Phases

### Phase 1 — Foundation
- Create repository.
- Establish Go project structure.
- Establish React project.
- Configure SQLite.
- Add migrations.
- Add configuration management.
- Add logging.
- Add health endpoint.
- Create project documentation and pause/resume protocol.
- Set up testing and Git.

Acceptance: application starts locally, connects to SQLite, and has documented development instructions.

### Phase 2 — Market Data
- Implement Alpaca market data client.
- Retrieve symbols and historical candles.
- Retrieve eligible current market data.
- Handle market calendars.
- Add caching and persistence.
- Add data validation.

Acceptance: application reliably retrieves and stores market data and identifies stale or incomplete data.

### Phase 3 — Strategy and Scanner
- Implement indicators.
- Implement market scanner.
- Implement momentum strategy.
- Add strategy configuration.
- Add signal history.

Acceptance: scanner generates repeatable, testable trading signals without AI.

### Phase 4 — Local AI
- Configure Ollama.
- Implement AI provider interface.
- Integrate selected local model.
- Implement structured JSON validation.
- Store AI analyses.
- Add model evaluation support.

Acceptance: local model can analyze candidates and produce validated recommendations without external cloud inference.

### Phase 5 — Risk and Simulation Engine
- Implement virtual account.
- Implement simulated order management.
- Implement simulated fills.
- Implement position management.
- Implement risk engine.
- Implement persistence and restart recovery.
- Add autonomous scheduler.

Acceptance: the system can autonomously execute a complete simulated trading cycle with $1,000 virtual capital and enforce all risk limits.

### Phase 6 — Dashboard
- Implement all required pages.
- Add live account updates.
- Add charts.
- Add trade history.
- Add AI analysis display.
- Add simulation controls and status.

Acceptance: user can monitor and control the simulation from a local dashboard.

### Phase 7 — Backtesting
- Implement historical backtesting.
- Model costs and slippage.
- Add out-of-sample testing.
- Compare AI-assisted and non-AI strategies.

Acceptance: historical results are reproducible and account for execution assumptions.

### Phase 8 — Thirty-Day Autonomous Simulation
- Initialize the $1,000 virtual account.
- Start autonomous trading.
- Run during eligible market sessions.
- Record all decisions and executions.
- Monitor application health.
- Recover automatically after restarts.
- Produce daily performance summaries.
- Generate the final 30-day report.

Acceptance: a complete 30-calendar-day simulation with an auditable trading history and final performance report.

### Phase 9 — Paper-Trading Evaluation
Only after the simulation and performance review:

- Evaluate Alpaca paper trading.
- Compare simulated and paper execution.
- Assess data quality and slippage.
- Validate risk controls.
- Decide whether additional simulation is necessary.

Live trading remains disabled unless the user separately requests and explicitly authorizes a future implementation.

## 17. Initial Environment Configuration

Create `.env.example` with placeholders only:

```env
APP_ENV=development
APP_HOST=127.0.0.1
APP_PORT=8080

DATABASE_PATH=./data/gopher-capital.db

OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_MODEL=

ALPACA_API_KEY=
ALPACA_SECRET_KEY=
ALPACA_DATA_FEED=iex

TRADING_MODE=simulation
SIMULATION_STARTING_CAPITAL=1000
SIMULATION_DURATION_DAYS=30
LIVE_TRADING_ENABLED=false
```

Never place actual secrets in example files or source control.

## 18. Coding Agent Instructions

Work incrementally.

Start with Phase 1 only.

Do not implement all phases at once.

Before coding:

1. Review this document.
2. Create `CLAUDE.md`.
3. Create `PROJECT.md`.
4. Create `ROADMAP.md`.
5. Create `PROGRESS.md`.
6. Create `DECISIONS.md`.
7. Create `NEXT_SESSION.md`.
8. Initialize Git.
9. Present the proposed repository structure.

Then implement Phase 1 and verify it before proceeding.

Use local-first implementations and avoid unnecessary paid dependencies.

Do not introduce microservices.

Do not introduce cloud AI dependencies.

Do not implement live order execution during the initial phases.

Do not allow AI to bypass deterministic risk controls.

Follow the subscription-aware pause/resume protocol throughout development.

At the end of each phase, provide a concise summary of completed work, test results, outstanding issues, and the next phase.

## 19. Definition of Done

The initial product is considered complete when:

- The application runs locally on the MacBook.
- Ollama provides local AI inference.
- The Go backend manages strategy, risk, and execution.
- The React dashboard provides complete visibility.
- The SQLite database preserves all state.
- The market scanner operates automatically.
- The system can autonomously trade a $1,000 virtual portfolio.
- Risk limits are enforced independently of AI.
- The simulator models execution costs and slippage.
- The 30-day simulation can recover from restarts.
- All decisions and orders are auditable.
- Backtesting is available.
- The final 30-day performance report is generated.
- Project documentation supports reliable pause-and-resume development.
- No real-money orders have been placed during the initial simulation.

**Primary objective: Build a reliable, locally hosted autonomous trading research system that can demonstrate measurable performance before any consideration of real-money trading.**