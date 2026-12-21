//go:build integration

package integration

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"github.com/mormm/boxing/internal/db"
)

// snapshotRow is one persisted boxer's determinism-relevant columns.
// level/health/energy are DB defaults on this path, not the generated values,
// so they are intentionally excluded.
type snapshotRow struct {
	name     string
	nickname string
	px, py   float64
	s, d, a  float64
}

// snapshot reads the persisted core fields for every boxer, ordered by name.
// Names are unique within a DB (the seed path skips intra-batch duplicates
// by-name), so ORDER BY name is a total order and two same-seed snapshots line
// up row-for-row.
func snapshot(t *testing.T, db *sql.DB) []snapshotRow {
	t.Helper()
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `
		SELECT name, nickname, position_x, position_y, strength, defense, agility
		FROM boxers ORDER BY name`)
	if err != nil {
		t.Fatalf("snapshot query: %v", err)
	}
	defer rows.Close()

	var out []snapshotRow
	for rows.Next() {
		var r snapshotRow
		var nick sql.NullString
		if err := rows.Scan(&r.name, &nick, &r.px, &r.py, &r.s, &r.d, &r.a); err != nil {
			t.Fatalf("scan row: %v", err)
		}
		r.nickname = nick.String // NULL -> ""
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate rows: %v", err)
	}
	return out
}

// first returns at most n rows for a compact failure message.
func first(n int, rows []snapshotRow) []snapshotRow {
	if n > len(rows) {
		n = len(rows)
	}
	return rows[:n]
}

// personaRow is one persona's determinism-relevant columns (MAT-180).
type personaRow struct {
	boxerID   int
	archetype string
	drives    [5]float64 // aggression, discipline, ambition, caution, potential
}

// snapshotPersonas reads every persona, ordered by boxer_id.
func snapshotPersonas(t *testing.T, db *sql.DB) []personaRow {
	t.Helper()
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `
		SELECT boxer_id, archetype, aggression, discipline, ambition, caution, potential
		FROM personas ORDER BY boxer_id`)
	if err != nil {
		t.Fatalf("persona snapshot: %v", err)
	}
	defer rows.Close()

	var out []personaRow
	for rows.Next() {
		var p personaRow
		if err := rows.Scan(&p.boxerID, &p.archetype, &p.drives[0], &p.drives[1], &p.drives[2], &p.drives[3], &p.drives[4]); err != nil {
			t.Fatalf("scan persona: %v", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate personas: %v", err)
	}
	return out
}

// ageRow is one boxer's seeded age (MAT-182).
type ageRow struct {
	boxerID int
	age     int
}

// snapshotAges reads every boxer's age, ordered by id.
func snapshotAges(t *testing.T, db *sql.DB) []ageRow {
	t.Helper()
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `SELECT id, age FROM boxers ORDER BY id`)
	if err != nil {
		t.Fatalf("age snapshot: %v", err)
	}
	defer rows.Close()

	var out []ageRow
	for rows.Next() {
		var a ageRow
		if err := rows.Scan(&a.boxerID, &a.age); err != nil {
			t.Fatalf("scan age: %v", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate ages: %v", err)
	}
	return out
}

// goalRow is one goal's determinism-relevant columns (MAT-184).
// priority is REAL in the schema (00018_goals.up.sql), not an integer.
type goalRow struct {
	boxerID  int
	goalType string
	priority float64
}

// snapshotGoals reads every goal, ordered by (boxer_id, type, priority, id);
// the trailing id makes the order total even if two goals share type+priority.
func snapshotGoals(t *testing.T, db *sql.DB) []goalRow {
	t.Helper()
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `
		SELECT boxer_id, type, priority FROM goals ORDER BY boxer_id, type, priority, id`)
	if err != nil {
		t.Fatalf("goal snapshot: %v", err)
	}
	defer rows.Close()

	var out []goalRow
	for rows.Next() {
		var g goalRow
		if err := rows.Scan(&g.boxerID, &g.goalType, &g.priority); err != nil {
			t.Fatalf("scan goal: %v", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate goals: %v", err)
	}
	return out
}

// TestSeedPopulation_CoreDeterministic pins the MAT-185 acceptance criterion
// end-to-end: the persisted AI population is a pure function of (worldSeed,
// count). Same seed + count reproduces an identical population; a different
// seed produces a different one. It also covers the combined generation
// (MAT-180 persona, MAT-182 age, MAT-184 goals) which never ran under a seed
// before this branch.
func TestSeedPopulation_CoreDeterministic(t *testing.T) {
	dbA, _ := db.FreshDatabaseWithMigrations(t, "pop_det_a", true)
	dbB, _ := db.FreshDatabaseWithMigrations(t, "pop_det_b", true)
	dbC, _ := db.FreshDatabaseWithMigrations(t, "pop_det_c", true)
	if dbA == nil || dbB == nil || dbC == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}

	const n = 25
	if err := db.SeedDatabaseWithSeed(dbA, "population", n, 101); err != nil {
		t.Fatalf("seed A: %v", err)
	}
	if err := db.SeedDatabaseWithSeed(dbB, "population", n, 101); err != nil {
		t.Fatalf("seed B: %v", err)
	}
	if err := db.SeedDatabaseWithSeed(dbC, "population", n, 102); err != nil {
		t.Fatalf("seed C: %v", err)
	}

	snapA := snapshot(t, dbA)
	snapB := snapshot(t, dbB)
	snapC := snapshot(t, dbC)

	// Review Focus #4: non-empty, same-sized population. The created count may
	// be < n because intra-batch duplicate names are skipped by-name; that skip
	// is deterministic, so the two same-seed runs still agree on both size and
	// rows.
	if len(snapA) == 0 {
		t.Fatal("seed A produced no boxers")
	}
	if len(snapA) != len(snapB) {
		t.Fatalf("same seed, different population size: A=%d B=%d", len(snapA), len(snapB))
	}

	// Same seed + count -> identical persisted population.
	if !reflect.DeepEqual(snapA, snapB) {
		t.Fatalf("same seed 101 produced different persisted populations:\nA[:3]=%+v\nB[:3]=%+v",
			first(3, snapA), first(3, snapB))
	}

	// Different seed -> different population (the seed actually flows through).
	if reflect.DeepEqual(snapA, snapC) {
		t.Fatal("seed 101 and seed 102 produced identical persisted populations (seed not applied)")
	}

	// Stat-bounds invariant: every core stat sits within the CalculateStat
	// clamp range [5, 98].
	for i, r := range snapA {
		for _, v := range []float64{r.s, r.d, r.a} {
			if v < 5 || v > 98 {
				t.Fatalf("boxer %d (%q) stat %f out of bounds [5,98]", i, r.name, v)
			}
		}
	}

	// --- Combined generation (MAT-180 / 182 / 184) under a seed ---
	// These tables are written in the same loop as the core boxer; before this
	// branch nothing exercised them under a seed. Same seed -> identical,
	// different seed -> different, and non-empty (the writes actually ran).

	// MAT-180 persona.
	persA, persB, persC := snapshotPersonas(t, dbA), snapshotPersonas(t, dbB), snapshotPersonas(t, dbC)
	if len(persA) == 0 {
		t.Fatal("no personas seeded (MAT-180 write silently failed?)")
	}
	if !reflect.DeepEqual(persA, persB) {
		t.Fatal("same seed 101 produced different personas (MAT-180 not deterministic)")
	}
	if reflect.DeepEqual(persA, persC) {
		t.Fatal("seed 101 vs 102 produced identical personas (seed not applied to MAT-180)")
	}

	// MAT-182 age (age column only; age_as_of is wall-clock, intentionally excluded).
	ageA, ageB, ageC := snapshotAges(t, dbA), snapshotAges(t, dbB), snapshotAges(t, dbC)
	if len(ageA) == 0 {
		t.Fatal("no ages seeded (MAT-182 write silently failed?)")
	}
	if !reflect.DeepEqual(ageA, ageB) {
		t.Fatal("same seed 101 produced different ages (MAT-182 not deterministic)")
	}
	if reflect.DeepEqual(ageA, ageC) {
		t.Fatal("seed 101 vs 102 produced identical ages (seed not applied to MAT-182)")
	}

	// MAT-184 goals.
	goalsA, goalsB, goalsC := snapshotGoals(t, dbA), snapshotGoals(t, dbB), snapshotGoals(t, dbC)
	if len(goalsA) == 0 {
		t.Fatal("no goals seeded (MAT-184 write silently failed?)")
	}
	if len(goalsA) != len(goalsB) {
		t.Fatalf("same seed, different goal counts: A=%d B=%d", len(goalsA), len(goalsB))
	}
	if !reflect.DeepEqual(goalsA, goalsB) {
		t.Fatal("same seed 101 produced different goals (MAT-184 not deterministic)")
	}
	if reflect.DeepEqual(goalsA, goalsC) {
		t.Fatal("seed 101 vs 102 produced identical goals (seed not applied to MAT-184)")
	}
}
