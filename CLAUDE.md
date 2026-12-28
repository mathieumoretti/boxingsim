# Boxing Simulation Project

## Overview
A Go-based boxing simulation game with a REST API backend and React frontend. Players manage a boxer's career in a shared, persistent world: schedule training, book fights, manage fatigue and rest, use recovery consumables, and climb the world rankings. A separate worker process drives the "world clock" — game time advances automatically and scheduled events (training completion, rest/recovery, fight scheduling) are processed from a Postgres event queue.

## Repository Structure

```
.
├── adr/                    # Architecture Decision Records (000–009; three ADRs share the 009 number)
├── bin/                    # Built Go binaries (build output)
├── cmd/
│   ├── server/             # Main API server binary (bin/boxing)
│   ├── worker/             # World clock worker (event processing)
│   ├── seed/               # Seeding: reference data, dev data, AI population, full world
│   └── migrate/            # Goose migration runner
├── config/                 # Viper YAML configs: development.yaml, test.yaml, production.yaml
├── db/migrations/          # Goose migrations (00001–00014)
├── docs/                   # Project documentation (see Documentation section)
├── internal/
│   ├── auth/               # JWT auth service + middleware
│   ├── boxer/              # Boxer domain logic
│   ├── db/                 # Migration runner (embedded migrations)
│   ├── domain/             # Shared concepts: GameTime, typed IDs, pagination, status, transactions, validation (MAT-127)
│   ├── errors/             # Standardized error codes and response format (MAT-129)
│   ├── fight/              # Deterministic fight simulation (ADR-009)
│   ├── handler/            # HTTP handlers: auth, boxer, fight, training, opponent, rankings, dashboard, world clock, consumables
│   ├── integration/        # Integration + E2E tests (auth flow, full gameplay loop)
│   ├── model/              # Data models / DTOs, WorldClockModel
│   ├── platform/           # Cross-cutting: config, cors, database, logger, middleware, redis, spa
│   ├── seeding/            # World/boxer generation logic
│   ├── service/            # Business logic: boxer, fight, training, fatigue, recovery, progression, rankings, opponent discovery, event processing/cleanup
│   ├── store/              # Data access: boxer, fight, training sessions, scheduled events, consumables, rankings
│   ├── training/           # Training domain logic
│   └── world/              # World clock ticker
├── src/                    # LIVE React frontend (entry: src/index.js)
│   ├── components/         # ~40 feature components + ui/ component library (MAT-150)
│   ├── pages/              # React Router pages
│   ├── services/           # API client layer
│   ├── context/ hooks/     # React state management
│   ├── test/               # Jest + Testing Library suites
│   └── design-tokens.css   # Design token definitions (MAT-146)
├── public/                 # index.html template used by webpack
├── dist/                   # Production build output (served by the Go server)
├── frontend/               # Legacy directory — design mockups + untracked stale copies; NOT part of the running app
├── package.json            # Frontend npm config lives at repo ROOT (not in frontend/)
├── webpack.config.js       # Entry ./src/index.js → ./dist
├── jest.config.js          # Frontend tests (root)
├── tailwind.config.js      # Tailwind CSS 3 (full migration complete)
├── docker-compose.yml      # PostgreSQL 16 (port 5433) + Redis
└── memory/                 # Standalone design docs (e.g. MAT-RECOVERY-SYSTEM-design.md)
```

## Architecture

- **Backend layering**: `handler` (HTTP) → `service` (business logic) → `store` (SQL). Domain rules live in `internal/domain`, `internal/fight`, `internal/training`, `internal/boxer`.
- **Shared concepts** (MAT-127): typed IDs (`internal/domain/id.go`), `GameTime` (game-time arithmetic vs wall-clock), status enums, pagination helpers — use these instead of ad-hoc strings/ints.
- **World clock**: authoritative game-time anchor in Postgres, advanced by the worker. All event scheduling (`event_time`) is in game time. Events must be scheduled relative to `gameTime.Add(...)`, never wall-clock.
- **Worker authority**: PostgreSQL advisory locks ensure only one worker instance processes the event queue at a time. Workers apply random startup jitter to avoid thundering herds.
- **Event system**: scheduled events (training completion, rest/recovery, fight start) live in a Postgres event table; a cleanup job auto-removes abandoned/failed events older than the configured age (MAT-138/143).
- **Redis**: used for rankings cache and general caching.
- **SPA serving**: the Go server serves `./dist` with an SPA fallback handler (`internal/platform/spa`) so React Router paths work on refresh.

## Core Game Loop

1. **Training** — schedule sessions (fatigue/energy cost, stat gains with diminishing returns, XP/levels); completes automatically when the worker advances game time past the session's end.
2. **Fatigue & rest** — fatigue accumulates with fights/training; forced rest when exhausted; rest duration and recovery benefit scale with rest length (see `docs/game-mechanics.md`).
3. **Fights** — booking requires a minimum lead time from current game time; deterministic round-based simulation (versioned, `internal/fight`); outcomes update career record, stats, and rankings.
4. **Recovery & consumables** (MAT-153) — post-fight recovery scheduling plus consumable items (inventory, `/boxers/{id}/use-consumable`).
5. **Rankings** — recalculated after fights, cached in Redis, invalidated on demand (MAT-115 audit fixes applied).
6. **Opponent discovery** — scored opponent suggestions and match validation (`/opponents/best_match`, `/opponents/validate`).

## Configuration (Viper)

- **Package**: `internal/platform/config`
- **Priority**: Environment variables (`BOXING_` prefix) → `config/{BOXING_ENV}.yaml` → defaults
- **Secrets via env only**: `BOXING_JWT_SECRET` (REQUIRED), `BOXING_DATABASE_PASSWORD`
- **Key config sections** (see `config/development.yaml`):
  - `server` — host/port (default 127.0.0.1:8080)
  - `database` — Postgres (dev port 5433 via Docker)
  - `redis` — address
  - `worker` — `poll_interval_ms` (500 dev), `startup_jitter_max_ms` (5000 dev), `game_speed_factor` (60 dev; 600 was used for fast E2E runs)
  - `fight` — `min_schedule_hours` (24)
  - `events.cleanup` — abandoned-event age + cleanup interval (MAT-143)
- **Templates**: `.env.example` (committed), `.env.local` / `.env` (gitignored)
- **Full guide**: `docs/configuration.md`

## Worker Process

- **Binary**: `bin/worker` (`cmd/worker`)
- **Purpose**: advances the world clock and processes scheduled events (`event_time <= current_game_time`)
- **Safety**: advisory lock = single authoritative processor; startup jitter; idempotent event processing
- **Also runs**: abandoned/zombie event cleanup job
- **When to run**: alongside the dev server for end-to-end testing of training completion, rest/recovery, and fight scheduling

## Frontend

- **Location**: `src/` at the repo root (the `frontend/` directory is legacy/mockups only)
- **Stack**: React 18, react-router-dom 6, Babel + Webpack 5, Tailwind CSS 3 (full migration complete), Jest + React Testing Library
- **npm config lives at the repo root**: `npm start` (webpack-dev-server), `npm run build` → `dist/`, `npm test` (Jest)
- **Design system**: design tokens in `src/design-tokens.css` + `DESIGN.md`; reusable UI component library in `src/components/ui` (MAT-150); `PRODUCT.md` documents product-level UI decisions
- **API layer**: centralized service clients in `src/services/` (MAT-120)
- **Routes** (login-required): `/calendar` — world fight calendar page (MAT-196); `/fight/:id`, `/boxer/:id` deep links handled by the Go server's SPA fallback and the webpack dev-server rewrites
- **Testing**: ~350 component tests (MAT-169)

## API Endpoints

### Public
- `GET /health` — server status
- `POST /auth/register` / `POST /auth/login` — JWT auth
- `GET /training-types` — available training types
- `GET /world/time` — current game time
- `GET /world/events` — world event feed (MAT-181); filters `boxer_id`/`type`/`importance_min`, `page`/`limit` pagination
- `GET /news` — news feed of generated headlines (MAT-195); filters `importance`/`boxer_id`/`since` (RFC3339 game time), `page`/`limit` (default 25, max 100)
- `GET /world/fights` — world fight calendar (MAT-190/196); window `from`/`to` (default: next 14 game days), `limit` clamped [1,200]; returns fights enriched with boxer names and `player_involved`; feeds the `/calendar` page
- `GET /consumables` — all consumable items

### Protected (JWT)
- `GET /dashboard` — dashboard aggregate
- `GET/POST /boxers`, `GET/PUT /boxers/{id}` — boxer CRUD
- `GET /users/{id}/boxers` — user's boxers
- `POST /boxers/{id}/train`, `GET /boxers/{id}/training-sessions`, `GET /boxers/{id}/training-history`, `GET /boxers/{id}/stat-progression` — training
- `POST /training/{id}/complete`, `POST /training/bulk-complete` — training completion
- `POST /boxers/{id}/fights` / `POST /fights/book` — book fight
- `GET /boxers/{id}/upcoming-fight`, `GET /boxers/{id}/fights-history`, `GET /fights/active`, `GET /fights/{id}`, `DELETE /fights/{id}` — fights
- `GET /boxers/{id}/opponents`, `GET /opponents/best_match`, `POST /opponents/validate` — opponent discovery
- `GET /rankings`, `GET /rankings/{boxer_id}`, `GET /rankings/nearby/{boxer_id}`, `POST /rankings/invalidate`, `POST /rankings/recalculate` — rankings
- `GET /boxers/{id}/consumables`, `POST /boxers/{id}/use-consumable` — recovery/consumables

Canonical route list: `cmd/server/main.go`. Note: routes use `{id}` mux vars; some integration tests pin `{id:[0-9]+}` patterns.

## Database

- **Type**: PostgreSQL 16 (Docker Compose, host port 5433 → container 5432)
- **Migrations**: Goose files in `db/migrations/` (embedded; `internal/db` runs them — the server also runs migrations at startup)
- **Redis**: caching (rankings, general)
- **Seeding**: `make seed-ref` (reference boxers), `make seed-dev` (users + boxers), `make seed-pop COUNT=N` (AI population, default 100), `make world` (complete world)

## Development Workflow

### Initial Setup

```bash
make docker-up                      # Postgres + Redis
cp .env.example .env.local          # set BOXING_JWT_SECRET, BOXING_DATABASE_PASSWORD
make reset-dev                      # migrate + seed reference + seed dev
```

### Make Targets

| Command | Description |
|---------|-------------|
| `make build` | Build server → `bin/boxing` |
| `make build-worker` | Build worker → `bin/worker` |
| `make run` / `make dev` | Run built server / hot-reload with air |
| `make worker` / `make worker-run` / `make worker-dev` | Worker: go run / built binary / air hot-reload |
| `make test` | All Go tests (gotestsum) |
| `make test-unit-only` | Unit tests only (no DB) |
| `make test-integration` | Integration tests (isolated `test_*` DB per test) |
| `make test-db` / `make test-db-clean` | Verify test DB connectivity / drop orphaned test DBs |
| `make lint` / `make fmt` | golangci-lint / gofmt |
| `make migrate` | Run migrations |
| `make seed-ref` / `make seed-dev` / `make seed-pop COUNT=N` / `make world` | Seeding |
| `make reset-dev` | migrate + seed-ref + seed-dev |
| `make snapshot-save` | Save full simulation state (`NAME=pre-reset`) |
| `make snapshot-load` | Load a saved state (`NAME=pre-reset FORCE=1`) |
| `make snapshot-list` | List saved snapshots |
| `make frontend-build` / `make frontend-dev` | `npm run build` / `npm start` (run at repo root) |
| `make docker-up` / `make docker-down` | Docker services |

### Frontend Development (repo root)

```bash
npm install
npm start        # dev server with hot reload
npm run build    # production build → dist/
npm test         # Jest component tests
```

## Testing Strategy

- **Go unit tests**: per-package `*_test.go`, pure logic; run with `make test-unit-only` (skips `internal/integration`)
- **Integration tests**: `internal/integration/` — real Postgres with an isolated `test_*` database per test (safety: fails fast if test DB config is missing); E2E auth-flow and full-gameplay-loop tests (MAT-135: training → booking → worker processing → rankings → recovery)
- **Frontend**: Jest + Testing Library, ~350 tests across component suites (MAT-169)
- **CI**: lint + coverage + security scanning + frontend build/test (MAT-134)
- Docs: `docs/testing-strategy.md`, `docs/integration-testing.md`

## Documentation

- `docs/configuration.md` — configuration guide
- `docs/game-design-document.md` — GDD (canonical game vision)
- `docs/game-mechanics.md` — fatigue, rest, training formulas
- `docs/database-design.md` / `docs/database-seeding.md` — schema and seeding
- `docs/rankings-api.md` — rankings endpoint contract
- `docs/testing-strategy.md` / `docs/integration-testing.md` — testing
- `docs/error-codes.md` — API error format (MAT-129)
- `docs/phase-2-stabilization-summary.md` — Phase 2 audit outcomes
- `DESIGN.md` / `PRODUCT.md` — design system and product UI decisions
- `adr/` — Architecture Decision Records

## Current Status

- **Phase 1 (Core)** ✅ — auth, boxer CRUD, training, fights, world clock, worker, rankings, opponent discovery, recovery/consumables (MAT-153)
- **Phase 2 (Stabilization, MAT-110–137)** ✅ — backend/frontend/DB/test/UI audits, standardized errors + transactions + worker hardening, design tokens + UI component library + full Tailwind migration, CI/CD quality gates, E2E gameplay regression test (MAT-135), zombie-event prevention/cleanup (MAT-138/143)
- **Phase 3 ("A Living Boxing World", P-MAT-8, MAT-178–208)** 🚧 — in progress (5 workstream milestones; track via Linear)

## Local Environment
* This machine runs Claude Code against a **local model only** (~128k context, ~24GB VRAM). Never dispatch subagents with an Anthropic model override (`haiku`/`sonnet`/`opus`) — those models don't exist here and the dispatch fails; omit the model so subagents inherit the session's local model.
* Run subagents **sequentially** (one at a time); parallel dispatch exhausts VRAM.

## Common Issues

### "role 'boxing' does not exist"
```bash
make docker-up
docker-compose exec postgres psql -U postgres
# Then: CREATE USER boxing WITH PASSWORD '...';
```

### Configuration not loading
Check `BOXING_ENV` and that `config/{env}.yaml` exists; env vars use the `BOXING_` prefix.

### Test failures with "TEST_DB_HOST required"
Set the `TEST_DB_*` (or `BOXING_DATABASE_*`) variables before running integration tests.

### Stale build artifacts at repo root
`*.exe`, `integration.test.exe`, `server.exe`, `worker.exe` at the root are stray Windows build outputs — the canonical build target is `bin/boxing` / `bin/worker`.

## File Path Rules
* Always use Windows-style backslashes (`\`) for file operations.
* Always use absolute paths with drive letters (e.g. `C:\path\to\project\main.go`).
* NEVER use relative paths or forward slashes.

## Go Writing Rules
* If a file write or edit fails due to string matching, do not retry with Edit tool.
* Fall back immediately to writing the file using PowerShell: `New-Item -Force` or redirect.
