# AI Decision Logging Contract

MAT-179 / ADR-010. This is the reference every follow-up AI issue
(MAT-184 goals, MAT-186 development/recovery, MAT-189 matchmaking,
MAT-187 retirement) must follow when it makes an AI decision.

## 1. Purpose

ADR-010 requires every AI decision to be **inspectable and reproducible**.
When a boxer "decides" something, we must be able to answer later, from the
database alone: what candidates existed, which was chosen, with which
utility values, by which version of which subsystem, and why that choice
is deterministic. This contract — and the code that implements it
(`internal/ai`, `internal/store`, `internal/service`) — is how we answer
that question.

## 2. When you must log

Any AI subsystem that **chooses among candidate actions** logs exactly one
`ai_decisions` row per decision. The current closed set of subsystems is:

- `persona_generation`
- `development`
- `goals`
- `decision_scoring`
- `matchmaking`

One decision = one row. A subsystem that runs the same decision type for
several boxers logs one row **per boxer**.

## 3. Required record fields

The `ai_decisions` table (migration `00015_ai_decisions`) — what each
column means:

| Column | Meaning |
|--------|---------|
| `boxer_id` | The boxer the decision was made for (FK → `boxers`, cascade delete). |
| `decided_at_game_time` | **Game time** of the decision. Never wall clock. |
| `subsystem` | Which subsystem decided (closed set of five, enforced by `ai_decisions_subsystem_chk`). |
| `engine_version` | The version **of that subsystem** (`internal/ai/version.go`), e.g. `1.0.0`. |
| `seed` | The RNG seed the decision was made under (`ai.SeedAt`). |
| `action` | The action that was chosen. |
| `utilities` | The **full candidate→utility vector** — the explainability payload. |
| `inputs` | The exact snapshot the decision was computed from. |
| `created_at` | Real wall-clock insertion metadata (the only non-game-time column). |

The rows are append-only: application code never updates or deletes them.

## 4. Reproducibility guarantee

The decision core is a **pure function of `(inputs, seed)`**:
`ai.Decide(snapshot, rng)` consumes only the snapshot it is given and the
RNG it is handed. The seed is derived, never stored ad hoc:

```
seed = boxerID * 1000 + gameHour        // ai.SeedForBoxer
seed = ai.SeedAt(boxerID, gameTime)    // the API to call
```

So `Decide(snapshot, ai.NewRng(ai.SeedAt(boxerID, gameTime)))` reproduces
the same chosen action and the same utility vector, every time.

Assembling the record **via `ai.NewDecisionRecord`** is what stamps
`Seed`, `EngineVersion` (from the subsystem's `Version*` constant), and
`Inputs` (the snapshot's `Inputs()`). **Do not hand-build a
`DecisionRecord`** — the stamping and the subsystem ↔ version invariant
exist in one place only.

## 5. The transactional rule

The log row and the decision's effect commit or roll back **together**, in
one transaction. No orphaned decisions (logged but not applied) and no
partial state (applied but not logged).

Canonical usage:

```go
svc := service.NewDecisionService(db)
err := svc.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
    // apply the decision's effect using tx — same transaction as the log
    return nil
})
```

If the effect (or the log insert) fails, the whole unit rolls back.
For pure bookkeeping with no effect, `svc.RecordDecision(ctx, rec)`
wraps the same rule with a no-op effect.

## 6. Bounding rule

- One row per decision, carrying the **full (small) candidate vector** in
  `utilities`. No per-candidate streaming, no unbounded payload growth.
- `inputs` holds the snapshot the decision actually used — small by
  construction of the subsystem.
- **No secrets in any log**: no tokens, passwords, PII beyond the game's
  own model, no environment or network data.

## 7. Invariants

Rules a subsystem implementation must not violate:

- **(a) One `*ai.Rng` per decision.** `ai.Rng` is **not** concurrency-safe
  and not reusable — never share one across goroutines or across
  decisions, and never reuse a drained one. `ai.NewRng(seed)` per decision.
- **(b) Always assemble through `ai.NewDecisionRecord`** so
  `subsystem ↔ engine_version` cannot be mismatched. `LogTx` trusts its
  record; the invariant is upheld upstream.
- **(c) Nil `utilities`/`inputs` persist as `{}`**, never `NULL` (the
  columns are `NOT NULL DEFAULT '{}'`, and the store marshals nil maps to
  `{}`).
- **(d) `AIDecisionStore.LogTx` trusts its record** — it does not re-check
  the subsystem ↔ version pairing; that check lives in
  `ai.NewDecisionRecord` (unknown subsystem → `ai.ErrUnknownSubsystem`).
- **(e) Invalid/zero `boxer_id` is rejected before any SQL** —
  `LogTx`/`ListByBoxer`/`CountByBoxer` return
  `store.ErrInvalidBoxerID` without touching the database.

## 8. Version-bump procedure

To change a subsystem's algorithm:

1. Bump that subsystem's `Version*` constant in
   `internal/ai/version.go` — a deliberate, visible change in code review.
2. Re-pin the replay/golden tests (`internal/ai/*_test.go`) to the new
   behavior.
3. Ship. Every record assembled after the change is stamped with the new
   `engine_version`, so old and new decisions stay distinguishable in the
   log; replay of an old row means re-running the algorithm *at that
   version*, not today's.

## 9. How to add a subsystem to the closed set

1. Add a `Subsystem` constant **and** a `Version*` constant in
   `internal/ai/version.go`.
2. Add the new value to the `ai_decisions_subsystem_chk` CHECK constraint
   in a **new migration** (do not edit `00015`).
3. Add it to `ai.AllSubsystems()`.

The closed set stays complete in all three places, so the database
constraint, the Go code, and the tests never drift.
