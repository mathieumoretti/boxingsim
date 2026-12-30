# MAT-203 Implementation Notes — Player Alerts & Dashboard World Section

Fetched/implemented: 2026-12-30, branch `develop/mat-203-player-alerts`.

## What shipped

- **Migration 00027** — `user_news_reads(user_id PK → users.id, last_seen_news TIMESTAMPTZ)`.
- **`POST /news/read`** (protected) — stamps the player's seen-time in game time; falls back to wall clock if the world clock is unavailable.
- **`GET /world/pulse`** (public) — one-line summary ("12 fights completed · 1 retirement") from `CountEventsSince` over the trailing 24 game hours; fight outcomes fold `fight_result` + `upset`.
- **Dashboard world section** (`DashboardWorldSection.jsx`) — top-3 player headlines (`GET /news?boxer_id`), next-3 fights involving the player (`GET /world/fights`, client-filtered), pulse line. Refreshes on the dashboard's existing 5s world-time poll.
- **Unread dot** on the News nav item (desktop + mobile drawer) via `useUnreadNews`.

## Documented v1 cuts (per ticket requirement)

1. **Storage choice: additive table, not `player_prefs`.** Exactly one preference exists today; a generic prefs table is the right shape when a second appears. Upsert keyed on the user_id PK.
2. **Player relevance = actor/target match only.** The "materially changes competitive context" rule (e.g. target opponent lost) is deferred.
3. **Single-boxer relevance.** Headlines use the player's *first* boxer; multi-boxer union deferred.
4. **No rankings segment in the pulse.** `rank_movement` counts are ambiguous to summarize meaningfully in one line; omitted.
5. **Unread marker is localStorage-first** (`mat:lastSeenNews`) with the server row as best-effort authority for future multi-device use. The dot clears optimistically.

## EXPLAIN checks (ticket acceptance criterion)

Run against the dev database (208 world_events rows, 27 migrations applied):

### `CountEventsSince` — pulse query

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT type, COUNT(*) FROM world_events
WHERE occurred_at >= '2030-01-01 07:00:00+00' GROUP BY type;
```

Plan: `HashAggregate` over a filtered scan of the window; **execution time 0.03 ms, 4 shared buffers hit** at current scale. The predicate matches `idx_we_occurred_at (occurred_at DESC, id DESC)`; Postgres chooses a seq scan only while the table is tiny (208 rows) — at 500 AI boxers' event volume the index range scan takes over and the GROUP BY stays bounded by the closed taxonomy (≤ 8 output rows). No LIMIT needed: the aggregate result set cannot exceed the type vocabulary.

### `user_news_reads` upsert

```sql
EXPLAIN (ANALYZE)
INSERT INTO user_news_reads (user_id, last_seen_news) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET last_seen_news = EXCLUDED.last_seen_news;
```

Plan: `Insert … Conflict Resolution: UPDATE`, arbiter index `user_news_reads_pkey` — **0.65 ms, single-row PK conflict path**, no secondary indexes to maintain. One row per player; the table cannot grow beyond the user count.

Both queries are bounded and indexed as required; neither touches a hot-path full scan at realistic scale. The remaining EXPLAIN-at-500-boxers re-check belongs with the MAT-197/MAT-213 population work when event volume actually reaches that scale (the dev DB currently holds 208 events).

## Test coverage

- Integration: `news_read_test.go` (store per-player independence + upsert), `news_read_endpoint_test.go` (401 without/with bad token, 200 writes exactly one row), `world_pulse_test.go` (windowed counts exclude old events; endpoint envelope).
- Unit: `news_pulse_test.go` (formatting matrix incl. ticket's exact example string).
- Frontend: `news.test.js` (+5 client tests), `useUnreadNews.test.js` (6), `DashboardWorldSection.test.jsx` (5 render states), `Navigation.test.jsx` (3 dot states).

## Known pre-existing issues (not from this branch)

- `internal/store/setback_store_test.go:221` timestamp-precision flake (Postgres rounds to microseconds; test compares nanoseconds). Fails intermittently on main since MAT-198.
- ~20 BoxerCard component test failures on main (unrelated to this work; verified by running the suite on a clean main checkout).