.PHONY: help build run dev worker test lint fmt docker-up docker-down clean frontend-build frontend-dev seed db-create migrate seed-ref seed-dev world reset-dev test-db test-db-clean test-unit-only test-integration snapshot-save snapshot-load snapshot-list seed-pop

.DEFAULT_GOAL := help

help:
	@echo "Boxing Simulator Development Commands"
	@echo "====================================="
	@echo "make build        - Build the application"
	@echo "make run          - Run the application directly with Go"
	@echo "make worker-run   - Run the world clock worker (processes scheduled events)"
	@echo "make worker-dev   - Run worker with hot reload using air"
	@echo "make dev          - Run server with hot reload using air (requires air to be installed)"
	@echo "make docker-up - Start all services using Docker Compose"
	@echo "make docker-down - Stop all Docker services"
	@echo "make test      - Run all tests"
	@echo "make lint      - Run linters (golangci-lint)"
	@echo "make fmt       - Format code with gofmt"
	@echo "make clean     - Clean build artifacts"
	@echo "make frontend-build - Build the frontend React app"
	@echo "make frontend-dev - Start frontend development server"
	@echo "make seed      - Seed the database with sample data"
	@echo "make db-create - Create database"
	@echo "make migrate   - Run database migrations"
	@echo "make seed-ref  - Seed reference data (championship boxers)"
	@echo "make seed-dev  - Seed development data (sample users + boxers)"
	@echo "make seed-pop  - Generate AI boxer population (COUNT=, SEED=; defaults COUNT=100 SEED=1)"
	@echo "make world     - Generate complete world (WORLD_COUNT=, SEED=; defaults WORLD_COUNT=500 SEED=1)"
	@echo "make reset-dev - Reset and reseed for development"
	@echo "make test-db   - Verify isolated test database connectivity"
	@echo "make test-db-clean - Remove orphaned test databases"
	@echo "make test-unit-only - Run unit tests only (fast, no database)"
	@echo "make test-integration - Run integration tests (uses BOXING_DATABASE_* or TEST_DB_* config)"
	@echo "make snapshot-save [NAME=...] - Save current simulation state (make snapshot-save NAME=pre-reset)"
	@echo "make snapshot-load [NAME=... FORCE=1] - Load saved simulation state"
	@echo "make snapshot-list - List saved snapshots"

build:
	go build -o bin/boxing cmd/server/main.go

build-worker:
	go build -o bin/worker cmd/worker/main.go

run: build
	./bin/boxing

dev:
	air

docker-up:
	docker-compose up -d

docker-down:
	docker-compose down

test:
	gotestsum ./...

lint:
	golangci-lint run

fmt:
	gofmt -w .

clean:
	rm -rf bin/
	rm -rf dist/

frontend-build:
	npm run build

frontend-dev:
	npm start

seed:
	go run cmd/seed/main.go

# Database commands
db-create:
	createdb -U boxing boxing

migrate:
	go run cmd/migrate/main.go up

seed-ref:
	go run cmd/seed/main.go reference

seed-dev:
	go run cmd/seed/main.go development

WORLD_COUNT ?= 500
SEED ?= 1
world:
	@echo "Generating complete world (count: $(WORLD_COUNT), seed: $(SEED))..."
	go run cmd/seed/main.go population --count=$(WORLD_COUNT) --seed=$(SEED)

# seed-pop: Generate AI boxer population (MAT-101)
# Usage: make seed-pop COUNT=50 SEED=7  # Generates 50 AI boxers from seed 7
#        make seed-pop                  # Generates default 100 AI boxers from seed 1
COUNT ?= 100
seed-pop:
	@echo "Generating AI boxer population (count: $(COUNT), seed: $(SEED))..."
	go run cmd/seed/main.go population --count=$(COUNT) --seed=$(SEED)

reset-dev: migrate seed-ref seed-dev

test-db: ## Verify isolated test database connectivity (uses BOXING_DATABASE_* or TEST_DB_* config)
	@echo "Verifying isolated test database connectivity..."
	psql --host $(BOXING_DATABASE_HOST) --port $(BOXING_DATABASE_PORT) -U $(BOXING_DATABASE_USER) -d postgres -c 'SELECT 1;'

test-db-clean: ## Remove all orphaned test_* databases from PostgreSQL
	@echo "Cleaning up orphaned test databases..."
	psql --host $(BOXING_DATABASE_HOST) --port $(BOXING_DATABASE_PORT) -U $(BOXING_DATABASE_USER) -d postgres -c "DROP DATABASE IF EXISTS $(SELECT datname FROM pg_database WHERE datname LIKE 'test_%');"

test-unit-only: ## Run unit tests only (fast, no database required)
	@echo "Running unit tests only..."
	gotestsum --format=short-verbose `go list ./... | grep -v 'internal/integration$'`

test-integration: ## Run integration tests with isolated database per-test (uses BOXING_DATABASE_* or TEST_DB_* config)
	@echo "Running integration tests..."
	gotestsum --format=short-verbose -- -tags=integration ./internal/integration/...

# Snapshot save/load (MAT-45)
# Usage: make snapshot-save NAME=pre-reset
#        make snapshot-load NAME=pre-reset FORCE=1
NAME ?= snapshot

snapshot-save:
	go run cmd/snapshot/main.go save --name=$(NAME)

snapshot-load:
	go run cmd/snapshot/main.go load $(NAME) $(if $(FORCE),--force)

snapshot-list:
	go run cmd/snapshot/main.go list

worker:
	go run cmd/worker/main.go

worker-run:
	./bin/worker

worker-dev:
	air -c .air-worker.toml
