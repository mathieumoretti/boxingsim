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

// TestSeedPopulation_CoreDeterministic pins the MAT-185 acceptance criterion
// end-to-end: the persisted AI population is a pure function of (worldSeed,
// count). Same seed + count reproduces an identical population; a different
// seed produces a different one.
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
}
