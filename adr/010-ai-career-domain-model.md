# 010 - Living Boxing World: AI Career & World Domain Model

**Date**: 2026-11-29
**Status**: Proposed
**Issue**: MAT-178 (Phase 3 gate — P-MAT-8 "Phase 3 — A Living Boxing World")
**Direction**: Owner-approved 2026-11-24 (recorded on MAT-178). This ADR implements that direction; it does not re-litigate it and does not expand scope beyond it.

## Context

Phase 2 shipped a working single-player loop: auth, boxer CRUD, training, deterministic fights, fatigue/recovery, point-based rankings, opponent discovery, a world clock with pause/resume/speed, and a worker that processes a Postgres event queue under an advisory lock. Phase 3 ("A Living Boxing World") introduces AI careers, autonomous decisions, rivalries, and world events. Before any implementation, the AI subsystems (persona, development, goals, matchmaking, news) need one coherent domain model so they do not fragment into ad-hoc columns.

### What the code provides today

- **Boxer model** (`internal/model/boxer.go`): stats (strength/defense/agility, 0–100), health, energy, XP/level, fatigue, `forced_rest_until`, `forced_recovery_until`, `next_available_at`, career counters (W-L-D, KO, knockdowns), map position. **No age, no personality, no goals, no relationships, no career lifecycle state** — a boxer can never retire.
- **Fight engine** (`internal/fight/fight.go`): transactional, `SELECT FOR UPDATE` locking, deterministic seed formula `fightID*1000 + boxer1ID + boxer2ID` with `rand.New(rand.NewSource(seed))`, algorithm version recorded per fight (`cfg.Fight.Simulation.Version`, ADR-009 pattern). The engine is pure stat-vs-stat — it knows nothing about personas, which is exactly where we want it to stay.
- **EventProcessor** (`internal/service/event_processor.go`): event types `training`, `rest`, `fight_simulate`, `other`, and `competition` — the last is an explicit no-op placeholder (`processCompetition`, line 221: "not yet implemented"). A ready-made hook for AI-fight execution.
- **Recovery** (`internal/service/recovery_service.go`): injury tiers (24/48/72 h), forced-recovery overlay, min-health-to-fight gate (50).
- **Rankings** (`internal/store/rankings.go`): point-based criteria (win rate, total fights, level, strength, power score) via `ORDER BY` + `RANK()` window functions; Redis cache with demand invalidation. No form/recency weighting.
- **World clock** (`internal/model/world_clock.go`, `internal/domain/gametime.go`): single-row anchor, `GameTime = anchor + elapsed_real × speed_factor`, pause/resume/set-speed, 60× default. All event scheduling is in game time.
- **Shared status machinery** (`internal/domain/status.go`, MAT-127): a `Status` interface with `CanTransitionTo`/`IsTerminal` — reusable for a career state machine.
- **Seeding** (`internal/seeding/`): 7 fighting-style archetypes (Brawler, Technician, Tank, Glass Cannon, All-Rounder, Counterpuncher, Speedster) in `archetypes.go` — **discarded after seeding**, since `ToBoxerCreate()` (population.go:87) copies only the three stats into `boxers`. The style information is lost. `names.go:167` seeds a package-level RNG from `time.Now().UnixNano()` — population generation is **non-deterministic**, which blocks reproducible fixture populations for AI testing.
- **Event ledger gap**: migrations 00001–00014 contain no news table, no event-history table, and no persona/goal/rivalry tables. `scheduled_events.boxer_id` is `NOT NULL` (every event belongs to a boxer — a constraint that conveniently fits per-boxer AI decision events).

### Known inconsistency to fix

The documented "AI = `user_id = 0`" convention cannot be satisfied today: `boxers.user_id` is `NOT NULL REFERENCES users(id)`, and the population seed actually assigns AI boxers to the admin user (`internal/db/seed.go:309`). Decision 2 below resolves this.

### Approved direction (MAT-178, 2026-11-24)

New tables for personas/goals/world events/rivalries; AI fights executed in the worker via the `competition` event type; news as generated rows; rankings v2 with form/recency weighting; rivalries as preferences (never gates); per-tick AI budget as worker config. Future phases may extend beyond this v1 scope.

## Decision

### 1. Persona model — fixed, closed vocabulary; 1:1 with boxer

A persona is a **small, fixed-vocabulary profile**, not a general AI framework:

| Dimension | Vocabulary | Range | Notes |
|-----------|-----------|-------|-------|
| `archetype` | the 7 existing seeding archetypes | enum | Reuses `internal/seeding/archetypes.go`; now **persisted** instead of discarded at seed time |
| `aggression` | — | 0–100 | Willingness to fight, risk appetite, chases rivals |
| `discipline` | — | 0–100 | Training adherence, rest consistency |
| `ambition` | — | 0–100 | Drives rank/record goals; sets goal priority |
| `caution` | — | 0–100 | Injury avoidance, prefers rest when fatigued, refuses dangerous fights |
| `potential` | — | 0–100 | Caps growth rate (see below) |

Rules:

- The vocabulary is **closed and defined once in `internal/domain`** (per MAT-127, enums/statuses live there). Adding a drive is a deliberate change: new column + config weight + utility term + test coverage. No free-form trait keys, no trait-composition rules, no moods/emotions.
- **Potential** scales stat gains: `gainMultiplier = 0.5 + 0.005 × potential` (→ 0.5×–1.0×), read by the training service; default, config-overridable. It modulates the *existing* diminishing-returns formula rather than replacing it.
- Archetype influences *starting* stat shape (seed) and a fixed per-stat utility bias in the decision engine (e.g. Brawler weights `train_strength` higher) — same 7 names the player already sees in seeding, so the vocabulary is stable and player-facing.

**Trade-off**: a closed vocabulary is exhaustive to test and keeps the utility engine auditable, at the cost of expressive flexibility. That is the point: Phase 3 needs *legible* AI, not a sandbox. Rimworld-style "thoughts" systems are explicitly out of scope (see §8).

### 2. Entity strategy — single `boxers` table for players and AI

**Decision: one `boxers` representation for both player and AI boxers.** No `ai_boxers` table, no separate identity table.

- **AI discriminator: `user_id IS NULL`** (no owning user). Migration: `ALTER TABLE boxers ALTER COLUMN user_id DROP NOT NULL;` — the FK to `users(id)` is *kept*; Postgres foreign keys accept NULL, so referential integrity for real user boxers is preserved at zero cost. A `boxer.IsAI()` helper (and store predicates) standardizes the check.
- This refines the documented `user_id = 0` convention rather than deviating from it: `0` is impossible under the existing FK, and `NULL` is the same semantic ("no owning user") without dropping referential integrity.
- The seed inconsistency is fixed in the same migration wave: population seeding passes NULL user instead of `adminUser.ID`.
- **Why not split**: a split table duplicates the entire fight, recovery, training, rankings, and opponent-discovery code paths (the fight engine, `FightService.SimulateFight`, locks both boxers by ID and cannot see the distinction anyway), and would force every query to union two tables. Phase 2's rankings, opponent discovery, and fight booking already treat all boxers uniformly — a split would be pure cost.

**Trade-off**: NULL-as-sentinel means "player-owned" and "AI-owned" are distinguished by absence rather than presence; code that wants AI boxers must remember `WHERE user_id IS NULL` (the helper predicates mitigate this). Acceptable: the alternative (a `kind` column) would duplicate the same information with more surface area.

### 3. Career state machine — active / resting / retired

```
                 rest decision / rest completes
        ┌───────────────────────────────────────────────┐
        ▼                                               │
     active ────────────────► resting ─────────────────┘
        │
        │ retire (AI decision or player action)
        ▼
     retired   (terminal — no un-retire in v1)
```

- Stored as `boxers.career_status TEXT NOT NULL DEFAULT 'active' CHECK (career_status IN ('active','resting','retired'))`, with transition validation via the existing `domain.Status` interface (`CanTransitionTo`, `IsTerminal`; MAT-127). `retired` is terminal.
- **Forced rest / forced recovery are overlays, not states.** The existing `forced_rest_until` / `forced_recovery_until` columns keep working as-is. A boxer may be `active` and temporarily unavailable. Availability is a computed predicate:
  `IsAvailableForAction() = (career_status = 'active') AND (forced_rest_until IS NULL OR < game_time) AND (forced_recovery_until IS NULL OR < game_time) AND (next_available_at IS NULL OR < game_time)`.
- **Age**: `boxers.age INT NOT NULL DEFAULT 21` plus `boxers.age_as_of TIMESTAMPTZ` (game time of last age sync). Age is synced lazily — any read path or AI decision tick computes `years_elapsed(game_time − age_as_of)` and increments. No dedicated aging events. Age feeds the retirement utility (a boxer past `worker.ai.retirement_age_threshold`, default 40, sees `retire` utility rise with age and fall with ambition).
- Consequences for follow-ups: rankings and opponent discovery must exclude `retired` boxers; the seed should give the initial population a realistic age spread and a few pre-retired legends (world flavor).

**Trade-off**: a column on `boxers` (chosen) keeps the state visible in every hot query without a JOIN; a `careers` table with transition history (rejected for v1) would buy an audit trail we don't need yet — re-introducible later without breaking the state vocabulary.

### 4. Goal model — closed types, active → achieved/abandoned

- Table `goals` (shape in §6). One boxer has **at most 3 active goals** (invariant enforced by the goal service, not the DB — it is a policy, not data integrity).
- **Closed type vocabulary** (v1):

| Type | Meaning | `params` example |
|------|---------|------------------|
| `rank_target` | Reach top N in a ranking criterion | `{"rank": 10}` |
| `record_target` | Career record milestone | `{"wins": 20}` or `{"knocks": 5}` |
| `skill_target` | Reach a stat threshold | `{"stat": "strength", "value": 80}` |
| `rival_challenge` | Defeat a specific boxer | `{"boxer_id": 123}` |

- **Lifecycle**: `active → achieved` (the goal's predicate becomes true, checked at decision ticks against a pure state read) or `active → abandoned` (retirement, goal age exceeded `worker.ai.goal_max_age_hours` default 30 d, or deliberately superseded). Goals are one-shot: a resolved goal is never reactivated; the AI generates a fresh goal of the same type instead. `resolved_at` + `resolution_note` record the outcome.
- **Selection**: when an AI boxer has fewer than 3 active goals at a decision tick, candidate goals are generated per type and scored by drive weighting — `ambition` scales `rank_target`/`record_target`, `aggression` scales `rival_challenge`, `discipline` scales `skill_target` — and the top candidates are chosen with the seeded RNG (deterministic given seed + inputs).
- **Re-evaluation**: every decision tick evaluates active-goal predicates (cheap pure checks) and applies the abandonment rules above. Achievement emits a `goal_achieved` world event (→ news, §7).

**Trade-off**: `params` is JSONB (flexible but untyped); the closed type set + a `params` schema documented per type (and validated in the goal service) keeps the flexibility bounded. One-table-per-goal-type (rejected) would be rigid against the approved "future phases extend this" intent.

### 5. AI decision engine — deterministic utility AI

The engine is **utility AI in the Rimworld pattern**: at each decision tick the AI enumerates every candidate action, scores each with one weighted utility function, and takes the highest score. No priority ladders, no behavior trees, no hand-ordered if/else chains. Consequences we get for free: behavior is *explainable* (the utility vector is logged), *tunable* (weights are worker config, the ADR-009 pattern), and *testable* (pure function of inputs).

#### 5.1 Candidate actions (v1 closed set)

`train_<type>` (one candidate per existing training type), `rest`, `book_fight:<opponent_id>`, `use_consumable:<consumable_id>`, `retire`, `idle`.

Opponent candidates come from the existing opponent-discovery scoring (`/opponents/best_match` pipeline) plus rivalry bonus (below). Actions that fail availability checks (§3) are pruned *before* scoring; pruning rules are data, not decisions.

#### 5.2 Utility contract

```
utility(action) =
      Σ_d  w_d · drive_d · signal_d(action, snapshot)   // drive-weighted state signals, each signal ∈ [0,1]
    +  G(action, activeGoals)                            // goal bonus: utility of advancing/blocking active goals
    +  R(action, rivalries)                              // rivalry bonus ONLY when action books a rival as opponent (preference, never a gate)
    −  C(action, snapshot)                               // cost: fatigue, health risk, injury risk, recovery debt
```

- `snapshot` is a plain struct (boxer stats, health/energy/fatigue, goals, rivalries, age, candidate list) — the decision function performs **no I/O and no wall-clock reads**.
- All `w_d`, `G`, `R`, `C` weightings live in worker config under `worker.ai.*` (mirrors `fight.simulation` config; env-overridable via the existing Viper pattern).
- **Algorithm version is a Go constant** `AIEngineVersion = "1.0.0"` recorded with every decision — the same code/config split the fight simulation uses (algorithm in code, parameters in config, version stamped per outcome).
- **Rivalries are preferences, never gates** (approved direction): `R()` can only *increase* the utility of choosing a rival as opponent (`intensity/100 × w_rival`); fight validation and booking never accept or reject on rivalry. Rivalry intensity evolves ±delta on fight outcomes between the pair (config deltas, clamped 0–100).

#### 5.3 Seeded RNG wrapper

- The engine never uses global `math/rand` and never reads `time.Now`.
- Per-decision seed, house formula style (cf. fight sim `fightID*1000 + b1 + b2`):
  `seed = boxerID*1000 + gameHour` where `gameHour = gameTime.Unix()/3600`.
- The seeded RNG is used only for: tie-breaking between the top-2 utilities (probability proportional to the utility margin), goal selection among top candidates, opponent selection among top candidates, and ±20% jitter on the next decision interval.
- Because the seed is a pure function of (boxer, game time), re-running the same tick over the same world state reproduces the same decision — even without consulting the decision log.

#### 5.4 Decision logging contract (inspectable + reproducible)

Every AI decision writes one row to `ai_decisions` (shape in §6):

```
{ boxer_id, decided_at_game_time, engine_version, seed,
  action,                              // chosen action
  utilities: { "<action>": <score>, … },   // full per-candidate score vector
  inputs: { …snapshot fields… } }           // the exact state used
```

Reproducibility guarantee: `Decide(snapshot, config, seed)` is a pure function — identical inputs imply identical action. The log row is the forensic record (who, when, why); the seed is the replay key. This satisfies MAT-178's "all AI decisions must be inspectable and reproducible (seed + inputs + version)".

#### 5.5 Worker integration and per-tick budget (approved: worker config)

- **New scheduled event type `ai_decision`** (constant `EventTypeAIDecision = "ai_decision"` in `internal/model`). It is per-boxer, so it fits `scheduled_events.boxer_id NOT NULL` without schema change.
- **Self-rescheduling chain**: the `ai_decision` handler (a real implementation where `processCompetition` is the model — a typed switch case in `EventProcessor`) runs `Decide`, applies the side effect through *existing* services (training scheduling, rest scheduling, consumable use, fight booking, retirement), then schedules the next `ai_decision` at `game_time + worker.ai_decision_interval_hours` (default 6) ± seeded jitter. One chain per AI boxer; the existing event lifecycle (pending → processing → completed/failed, idempotency, zombie cleanup MAT-138/143, advisory-lock single processor) all carry over unchanged.
- **AI fights**: the decision books a fight row through the existing booking path and emits a `competition` event at fight time. `processCompetition` (currently the no-op at event_processor.go:221) becomes the AI-fight executor: validate both boxers are still available, delegate to `FightService.SimulateFight`, and record the world event. Player-booked fights keep using `fight_simulate`; the two event types are the same handler with different provenance — the approved hook is used as-is.
- **Per-tick AI budget**: `worker.ai_budget_per_tick` (default 50) caps how many `ai_decision` events the worker processes per poll cycle; the remainder stays queued (no starvation). Ordering is deterministic: `(event_time, boxer_id)`. At 60× speed and 500 ms poll (dev), a 100-boxer population gets a full decision pass every few minutes of real time — comfortably within budget.

### 6. Persistence strategy — new tables (approved direction)

Personas, goals, rivalries, world events, and news have 1:1 profiles, lifecycles, M:N shape, or append-only history; they belong in their own tables. `boxers` keeps only identity-level attributes (`career_status`, `age`, `age_as_of`). Sketch (Dialect: PostgreSQL 16; final DDL in the follow-up migrations):

```sql
-- 1:1 persona profile
CREATE TABLE personas (
    boxer_id    INTEGER PRIMARY KEY REFERENCES boxers(id) ON DELETE CASCADE,
    archetype   TEXT NOT NULL,        -- closed: the 7 seeding archetypes
    aggression  REAL NOT NULL DEFAULT 50 CHECK (aggression BETWEEN 0 AND 100),
    discipline  REAL NOT NULL DEFAULT 50 CHECK (discipline BETWEEN 0 AND 100),
    ambition    REAL NOT NULL DEFAULT 50 CHECK (ambition BETWEEN 0 AND 100),
    caution     REAL NOT NULL DEFAULT 50 CHECK (caution BETWEEN 0 AND 100),
    potential   REAL NOT NULL DEFAULT 50 CHECK (potential BETWEEN 0 AND 100),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_personas_archetype ON personas(archetype);   -- population analysis

-- per-boxer goals with lifecycle
CREATE TABLE goals (
    id          SERIAL PRIMARY KEY,
    boxer_id    INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    type        TEXT NOT NULL CHECK (type IN ('rank_target','record_target','skill_target','rival_challenge')),
    params      JSONB NOT NULL DEFAULT '{}',
    priority    REAL NOT NULL DEFAULT 1.0,
    status      TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','achieved','abandoned')),
    resolved_at TIMESTAMPTZ,
    resolution_note TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_goals_boxer_status ON goals(boxer_id, status);
CREATE INDEX idx_goals_type ON goals(type) WHERE status = 'active';  -- world analysis

-- M:N directed rivalries (preference data, never a gate)
CREATE TABLE rivalries (
    id           SERIAL PRIMARY KEY,
    boxer_id     INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,  -- holder
    rival_boxer_id INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    intensity    REAL NOT NULL DEFAULT 50 CHECK (intensity BETWEEN 0 AND 100),
    source       TEXT NOT NULL CHECK (source IN ('seed','fight_loss','fight_win','world_event')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (boxer_id, rival_boxer_id),
    CHECK (boxer_id <> rival_boxer_id)
);
CREATE INDEX idx_rivalries_rival ON rivalries(rival_boxer_id);  -- "who wants me"

-- append-only ledger of significant world happenings (source of news)
CREATE TABLE world_events (
    id              BIGSERIAL PRIMARY KEY,
    type            TEXT NOT NULL,     -- closed: fight_result | upset | rank_movement | retirement | goal_achieved | rivalry_formed | rivalry_escalated
    importance      SMALLINT NOT NULL CHECK (importance BETWEEN 1 AND 3),
    actor_boxer_id  INTEGER REFERENCES boxers(id) ON DELETE SET NULL,
    target_boxer_id INTEGER REFERENCES boxers(id) ON DELETE SET NULL,
    fight_id        INTEGER REFERENCES fights(id) ON DELETE SET NULL,
    data            JSONB NOT NULL DEFAULT '{}',   -- KO flag, streak length, rank delta, …
    occurred_at     TIMESTAMPTZ NOT NULL,          -- game time
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_world_events_time  ON world_events(occurred_at DESC);
CREATE INDEX idx_world_events_type  ON world_events(type, importance);

-- generated player-visible news, one row per world event (approved)
CREATE TABLE news (
    id             BIGSERIAL PRIMARY KEY,
    world_event_id BIGINT NOT NULL UNIQUE REFERENCES world_events(id) ON DELETE CASCADE,
    headline       TEXT NOT NULL,
    body           TEXT NOT NULL,
    importance     SMALLINT NOT NULL CHECK (importance BETWEEN 1 AND 3),
    published_at   TIMESTAMPTZ NOT NULL,   -- game time
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_news_published ON news(published_at DESC);

-- forensic decision log (inspectable + reproducible, §5.4)
CREATE TABLE ai_decisions (
    id                    BIGSERIAL PRIMARY KEY,
    boxer_id              INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    decided_at_game_time  TIMESTAMPTZ NOT NULL,
    engine_version        TEXT NOT NULL,
    seed                  BIGINT NOT NULL,
    action                TEXT NOT NULL,
    utilities             JSONB NOT NULL,   -- per-candidate score vector
    inputs                JSONB NOT NULL,   -- exact snapshot used
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_ai_decisions_boxer_time ON ai_decisions(boxer_id, decided_at_game_time DESC);

-- boxers additions (identity-level only)
ALTER TABLE boxers
    ADD COLUMN career_status TEXT NOT NULL DEFAULT 'active'
        CHECK (career_status IN ('active','resting','retired')),
    ADD COLUMN age    INTEGER NOT NULL DEFAULT 21 CHECK (age >= 0 AND age <= 100),
    ADD COLUMN age_as_of TIMESTAMPTZ;
ALTER TABLE boxers ALTER COLUMN user_id DROP NOT NULL;   -- AI = user_id IS NULL (§2)
```

**Trade-off**: six new tables vs. extending `boxers` with JSONB bags or columns. New tables (approved) buy: M:N expressiveness (rivalries), lifecycle history (goals, `ai_decisions`), append-only ledgers (world_events, news), slim hot-path `boxers` rows, and clean per-feature migrations. Cost: JOINs for AI-tick snapshots — mitigated by a single snapshot query (CTE) per decision, batched within the worker tick.

#### 6.1 Rankings v2 (approved direction — consistency note)

Per the approved direction, rankings gain **form/recency weighting** in the follow-up milestones (not part of the 8 scope decisions, but the ADR must be consistent with it):

- `boxers.form_score REAL` + `boxers.form_as_of TIMESTAMPTZ`: decay-weighted last-5 outcomes (`+1` win, `0` draw, `−1` loss × `0.8^i`), recomputed at fight completion via the existing `onFightEnd` callback; Redis invalidation unchanged.
- A new ranking criterion `power_and_form` blends the existing power score with `form_score` (50/50 default, config-weighted), sitting alongside the current criteria rather than replacing them.
- The AI engine consumes the *same* ranking scores for `rank_target` goal predicates — one ranking source of truth.

### 7. World event taxonomy and news

- **Taxonomy**: closed type set (v1) with coarse types and fine-grained `data` JSONB:

| Type | Trigger (worker) | Typical importance |
|------|------------------|--------------------|
| `fight_result` | any completed fight (data: `is_knockout`, margin) | 1 |
| `upset` | lower-ranked boxer beats higher-ranked (data: rank gap) | 2 |
| `rank_movement` | top-10 entry/exit, rank-1 change of hands | 2–3 |
| `retirement` | a boxer retires (data: record, age) | 2 (3 if top-10) |
| `goal_achieved` | AI goal resolved `achieved` (data: goal type) | 1–2 |
| `rivalry_formed` | new rivalry above intensity threshold | 1–2 |
| `rivalry_escalated` | rivalry intensity crossed an escalation band after a fight | 1 |

- **Importance levels**: 1 = minor (routine), 2 = major (KO, upset, milestone), 3 = world (top-3 retirement, rank-1 change of hands, legendary record). Assigned by a rule table in config (`worker.ai.event_importance`) — deterministic, tunable, no RNG.
- **News as generated rows** (approved): every world event produces exactly one `news` row at recording time (worker side), headline/body from **deterministic templates** interpolated with event data (names, record, stakes). No free-form text generation — templates are config/seed data, so the same event always yields the same headline. A `GET /news` endpoint and UI feed are follow-up issues (Phase 3.4 "World Visible").
- **Trade-off**: one flat ledger + JSONB (chosen) vs. a table per event type (rejected): flat wins for "latest world news" and feed queries; the closed type set prevents untyped sprawl. The ledger is append-only — corrections are new events, matching the world-as-history model.

### 8. Explicit out-of-scope for Phase 3 (Phase 4 candidates)

- **Gyms, camps, teams, coaching** — no boxer affiliation or facility entities.
- **Weight classes** — v1 is a single global pool; opponent discovery keeps its current filtering.
- **Titles, belts, championships** — rankings only; no champion entity.
- **Social networks beyond rivalries** — no friendships, alliances, or manager relationships; `rivalries` is the sole relationship table.
- **Economy** — no purses, earnings, sponsors, or player currency.
- **Injury depth** — the existing recovery system (MAT-153) is the ceiling; no injury types, surgeries, or chronic conditions.
- **Popularity / fanbase** — no audience model; "importance" is a world-level editorial score, not a popularity score.
- **LLM-driven decisions or LLM-generated prose** — all AI is deterministic utility scoring; all news is template-generated. Reproducibility (§5.4) is a hard requirement an LLM path would break.
- **Mood/emotion systems** (Rimworld "thoughts" style) — the 4-drive + goal model is the ceiling for v1 persona expressiveness.

## Consequences

### Positive

1. **Coherent domain**: persona/goals/rivalries/events/news are one model; every follow-up issue (MAT-189→190→194, goals, news, rankings v2) implements against this contract without new global decisions.
2. **Reproducible AI**: pure decision function + seeded RNG + version-stamped decision log makes any AI behavior debuggable and regression-testable — the ADR-009 fight-sim discipline extended to agency.
3. **Zero new infrastructure**: reuses the world clock, `scheduled_events`, `EventProcessor` lifecycle, advisory-lock worker, rankings, Redis caching, and logger. No new runtime dependencies (MAT-178 technical constraint).
4. **Player and AI share one world**: single boxer table, one fight engine, one ranking source — the "living world" is a property of data, not of parallel systems.
5. **Explainability**: the utility vector in `ai_decisions` answers "why did my rival pick that fight?" without guesswork — directly supports the Phase 3.4 visibility milestones.

### Negative

1. Six new tables + three `boxers` columns: real schema surface, migration review, and seed backfill (existing AI boxers need persona rows).
2. The `user_id IS NULL` sentinel is easy to miss in ad-hoc queries; helper predicates must be used consistently (lint/review burden).
3. Utility weights are a tuning problem: a bad default weighting reads as "dumb AI". Mitigation: weights in config + deterministic fixtures mean tuning is a fast, repeatable loop.
4. `ai_decision` self-rescheduling grows `scheduled_events` volume (1 row per boxer per 6 game-hours); the existing cleanup job (MAT-143) must be verified to not prune live chains.

### Neutral

1. Player-visible behavior in Phase 3.1 is unchanged until AI ticks switch on; the schema ships first, behavior follows in milestone order.
2. `competition` and `ai_decision` event types both land in the processor's switch — small, local change to a hardened file.

## Alternatives Considered

1. **Behavior trees / priority ladders / GOAP** for the decision engine. Rejected: for a 6-action space, utility scoring is simpler to implement, trivially explainable (full score vector logged), and config-tunable; BT/GOAP machinery is overkill and would hide *why* an action was chosen.
2. **Persona/goal/rivalry data as JSONB columns on `boxers`**. Rejected: loses M:N expressiveness (rivalries), lifecycle history (goals), and bloats the hottest table in the system; also contradicts the approved "new tables" direction.
3. **Split `ai_boxers` table / separate AI identity**. Rejected: duplicates fight/recovery/rankings/opponent-discovery paths and forces unions in every query; the fight engine locks by boxer ID and cannot see the distinction.
4. **LLM-driven personas or decisions**. Rejected: non-deterministic (breaks the reproducibility contract), cost and latency in the worker hot path, and untestable. The approved direction and MAT-178 both require inspectable, reproducible decisions.
5. **Separate AI worker process or in-process goroutine service**. Rejected: the existing worker already owns the event queue, advisory locking, jitter, and cleanup; adding a parallel authority risks exactly the double-processing Phase 2 eliminated (MAT-112/113).
6. **Dedicated aging events / `birthday` event type**. Rejected in favor of lazy age sync (§3): same determinism, one fewer event type to process, clean.

## Test Strategy

(Design deliverable — no implementation code in this ADR; the strategy below binds the follow-up issues.)

1. **Seeded seeding first**: add `NewPopulationGeneratorWithSeed(seed int64)` in `internal/seeding` (generator owns a `*rand.Rand`; the `names.go` `time.Now()` package-global is replaced by an injectable source; default behavior unchanged). `make seed-pop` gains `--seed`; a small **fixture population** (≈10 boxers, one per archetype + age/record spread) is generated deterministically and used as the canonical AI test world.
2. **Determinism tests (core)**: for a fixed `(snapshot, config, seed)` triple, run `Decide` N times → identical chosen action *and* identical utility vector. Grid across archetypes × scenarios (fresh, fatigued, low-health, rival-opportunity, goal-attainable, near-retirement-age). Property: distinct seeds may (not must) produce distinct top-2 tie-breaks.
3. **Golden tests**: pin exact decision outputs for each fixture scenario against `AIEngineVersion = "1.0.0"`. Bumping the engine version requires re-pinning — algorithm regressions fail loudly.
4. **Unit tests, hermetic**: the engine takes a snapshot struct — no DB, no clock, no network. Rivalry-as-preference test: adding a rival to the candidate set strictly increases that opponent's utility and never removes any candidate.
5. **Integration tests** (isolated `test_*` DB per test, per existing convention): a due `ai_decision` event → expected side-effect events (training/rest row or fight row + `competition` event) and a self-rescheduled next `ai_decision`; a `competition` event executes the fight via `SimulateFight`; reprocessing is idempotent.
6. **Budget tests**: with `worker.ai_budget_per_tick = k` and `n > k` due events, exactly `k` process per cycle and the remainder stays queued in deterministic `(event_time, boxer_id)` order.
7. **RNG wrapper tests**: same seed → same sequence; different seed → different sequence (mirrors `internal/fight/simulation_test.go`).
8. **World-event → news tests**: each taxonomy type produces exactly one `news` row with the template-rendered headline; importance rules table covered row-by-row.

## References

- **Issue**: MAT-178 (Phase 3 gate), P-MAT-8 "Phase 3 — A Living Boxing World"; execution chain MAT-189 → MAT-190 → MAT-194
- **ADR-009** `adr/009-deterministic-fight-simulation.md` — the versioning + seeded-RNG + config-parameters pattern this ADR extends to agency
- **ADR-005** `adr/005-seeding-system.md`, **ADR-006** `adr/006-architecture-patterns.md` — modular monolith, domain packaging
- `internal/fight/fight.go` — deterministic fight engine (seed formula, transactional simulation)
- `internal/service/event_processor.go:221` — `processCompetition` no-op hook (AI-fight executor target)
- `internal/store/rankings.go` — point-based rankings + Redis cache (rankings v2 base)
- `internal/model/world_clock.go`, `internal/domain/gametime.go` — game-time authority
- `internal/seeding/archetypes.go` — the 7-archetype vocabulary adopted by `personas.archetype`
- `internal/seeding/names.go:167` — non-deterministic seeding RNG this ADR requires fixing (§Test Strategy 1)
- `internal/domain/status.go` (MAT-127) — `CanTransitionTo`/`IsTerminal` reused by the career state machine
- Approval record: MAT-178 Approval section, 2026-11-24
