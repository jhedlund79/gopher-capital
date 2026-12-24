# Run from the repository root. `.env` and `./data/` live here.
export GOTOOLCHAIN ?= auto

.PHONY: help setup build build-backend run-backend run-frontend dev backtest daily-backtest env-sync test test-backend test-frontend lint fmt docker-up docker-down market-check ai-check sqlc sim-status sim-start sim-pause sim-resume sim-emergency-stop install-agents uninstall-agents agents-status kill-switch kill-switch-release kill-switch-status mac-setup upgrade rollback restore-db backup-drill live-keys live-status arm-live disarm-live autoinvest-keys autoinvest-status autoinvest-disarm

help:          ## Show targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/\t/'

setup:         ## Install frontend deps; create/complete .env (adds missing settings, generates API_TOKEN)
	./scripts/env-sync.sh
	cd frontend && pnpm install

build: build-backend  ## Build backend binary and frontend bundle
	cd frontend && pnpm build

build-backend: ## Build backend/bin/server
	cd backend && go build -o bin/server ./cmd/server

run-backend: build-backend ## Run the API on 127.0.0.1:8080
	./backend/bin/server

run-frontend:  ## Run the Vite dev server on 127.0.0.1:5173 (proxies /api)
	cd frontend && pnpm dev

dev: build-backend ## Run backend + frontend together (Ctrl-C stops both)
	./scripts/dev.sh

test: test-backend test-frontend ## Run all tests

test-backend:  ## go vet + go test
	cd backend && go vet ./... && go test ./...

test-frontend: ## Typecheck + Vitest
	cd frontend && pnpm typecheck && pnpm test

lint:          ## gofmt check + oxlint
	@cd backend && test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	cd frontend && pnpm lint

fmt:           ## gofmt
	cd backend && gofmt -w .

daily-backtest: ## Test the daily strategies on free daily history next to holding SPY (read-only; DB=copy.db also compares with the saved intraday backtests)
	cd backend && go build -o bin/dailybacktest ./cmd/dailybacktest
	./backend/bin/dailybacktest $(if $(DB),-db $(DB))

market-check:  ## Check Alpaca market data with the keys in .env (read-only). SYMBOLS=AAPL,SPY STORE=1 optional
	cd backend && go build -o bin/marketcheck ./cmd/marketcheck
	./backend/bin/marketcheck $(if $(SYMBOLS),-symbols $(SYMBOLS)) $(if $(STORE),-store)

ai-check:      ## Check the local Ollama model in .env returns valid structured output (no market data or orders)
	cd backend && go build -o bin/aicheck ./cmd/aicheck
	./backend/bin/aicheck

sim-status:    ## Show the simulation state (server must be running)
	./scripts/sim.sh status

sim-start:     ## Start a new 30-day simulation with 1,000 USD of virtual capital (CONTINUOUS=1: no planned end; needs API_TOKEN in .env)
	./scripts/sim.sh start

sim-pause:     ## Pause new entries (open positions are still managed)
	./scripts/sim.sh pause

sim-resume:    ## Resume entries
	./scripts/sim.sh resume

sim-emergency-stop: ## Pause, cancel all orders and close all positions
	./scripts/sim.sh emergency-stop

kill-switch:   ## Engage the global kill switch: block all new entries (REASON="..." FLATTEN=1 also closes every position; works with the server down)
	./scripts/killswitch.sh engage "$(if $(REASON),$(REASON),engaged from the terminal)"

kill-switch-release: ## Release the kill switch (a paused session stays paused until resumed)
	./scripts/killswitch.sh release

kill-switch-status: ## Show the kill switch state
	./scripts/killswitch.sh status

live-keys:     ## macOS: store the LIVE Alpaca keys in the Keychain (prompts; never in .env) — D-057
	./scripts/live.sh keys

live-status:   ## Show the real-money lock: mode, dry run, armed, cap, exposure, what blocks arming
	./scripts/live.sh status

arm-live:      ## Arm real-money entries: type the confirmation phrase (needs TRADING_MODE=live, LIVE_TRADING_ENABLED=true, LIVE_DRY_RUN=false, all readiness met)
	./scripts/live.sh arm

disarm-live:   ## Stop new real-money entries now (exits keep working). REASON="..." optional
	REASON="$(REASON)" ./scripts/live.sh disarm

autoinvest-keys: ## macOS: store the keys of the monthly investing plan's own LIVE Alpaca account in the Keychain — D-077
	./scripts/autoinvest.sh keys

autoinvest-status: ## Show the monthly investing plan, its lock and what blocks a purchase
	./scripts/autoinvest.sh status

autoinvest-disarm: ## Stop real monthly purchases now (nothing is sold)
	./scripts/autoinvest.sh disarm

backup-drill:  ## Back up now, copy offsite (BACKUP_OFFSITE_DIR) and restore-drill the copy (server must be running)
	./scripts/backup-drill.sh

backtest:      ## Replay history: FROM=YYYY-MM-DD TO=YYYY-MM-DD SYMBOLS=SPY,AAPL PROFILE=conservative STRATEGIES=momentum,orb FETCH=1 (downloads bars first) NOCOSTS=1 (test only: with and without trading costs, saves nothing) — all optional
	cd backend && go build -o bin/backtest ./cmd/backtest
	./backend/bin/backtest -from "$(FROM)" -to "$(TO)" -symbols "$(SYMBOLS)" -name "$(NAME)" -profile "$(PROFILE)" -strategies "$(STRATEGIES)" $(if $(FETCH),-fetch,) $(if $(NOCOSTS),-no-costs,)

env-sync:      ## Add settings missing from .env (suggested values) and generate API_TOKEN if empty; never changes existing values
	./scripts/env-sync.sh

sqlc:          ## Regenerate sqlc code (needs: go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1)
	cd backend && sqlc generate

docker-up:     ## Build and start backend + frontend containers
	docker compose up --build -d

docker-down:   ## Stop containers
	docker compose down

install-agents: build ## macOS: start backend + dashboard (and ollama serve) at login via launchd; http://127.0.0.1:8080
	./scripts/agents.sh install

uninstall-agents: ## macOS: stop and remove the launchd agents (logs in ~/Library/Logs/GopherCapital are kept)
	./scripts/agents.sh uninstall

mac-setup:     ## macOS: check readiness to run unattended (sleep, power restart, auto-login, updates, heartbeat); APPLY=1 fixes the power settings with sudo
	./scripts/mac-setup.sh $(if $(APPLY),apply,check)

upgrade:       ## Safely install new code: refuses while the market and positions are open (FORCE=1), tests, builds, backs up, keeps bin/server.prev, restarts the agent
	./scripts/upgrade.sh upgrade

rollback:      ## Put back the previous server binary (bin/server.prev) and restart; prints the pre-migration backup to restore if needed
	./scripts/upgrade.sh rollback

restore-db:    ## Restore the database from a backup: FILE=data/backups/... (stops the agent, keeps the current db aside, asks to confirm)
	./scripts/restore-db.sh "$(FILE)"

agents-status: ## macOS: show launchd agent state and whether backend and Ollama answer
	./scripts/agents.sh status
