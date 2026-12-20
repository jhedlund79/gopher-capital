# Run from the repository root. `.env` and `./data/` live here.
export GOTOOLCHAIN ?= auto

.PHONY: help setup build build-backend run-backend run-frontend test test-backend test-frontend lint fmt docker-up docker-down market-check ai-check sqlc

help:          ## Show targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/\t/'

setup:         ## Install frontend deps and create .env if missing
	@test -f .env || (cp .env.example .env && echo "created .env from .env.example - set API_TOKEN")
	cd frontend && pnpm install

build: build-backend  ## Build backend binary and frontend bundle
	cd frontend && pnpm build

build-backend: ## Build backend/bin/server
	cd backend && go build -o bin/server ./cmd/server

run-backend: build-backend ## Run the API on 127.0.0.1:8080
	./backend/bin/server

run-frontend:  ## Run the Vite dev server on 127.0.0.1:5173 (proxies /api)
	cd frontend && pnpm dev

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

market-check:  ## Check Alpaca market data with the keys in .env (read-only). SYMBOLS=AAPL,SPY STORE=1 optional
	cd backend && go build -o bin/marketcheck ./cmd/marketcheck
	./backend/bin/marketcheck $(if $(SYMBOLS),-symbols $(SYMBOLS)) $(if $(STORE),-store)

ai-check:      ## Check the local Ollama model in .env returns valid structured output (no market data or orders)
	cd backend && go build -o bin/aicheck ./cmd/aicheck
	./backend/bin/aicheck

sqlc:          ## Regenerate sqlc code (needs: go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1)
	cd backend && sqlc generate

docker-up:     ## Build and start backend + frontend containers
	docker compose up --build -d

docker-down:   ## Stop containers
	docker compose down
