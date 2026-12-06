//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/seeding"
	"github.com/mormm/boxing/internal/store"
)

func TestSeedPopulation_WritesOnePersonaPerAIBoxer(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "persona_seed", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	const n = 25
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, 1); err != nil {
		t.Fatalf("SeedDatabaseWithSeed: %v", err)
	}

	// In a fresh "population" DB, every boxer is an AI boxer (owned by the admin
	// user the seeder creates). So: persona count == boxer count, and no boxer
	// is left without a persona row.
	var boxerCount int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM boxers`).Scan(&boxerCount); err != nil {
		t.Fatalf("count boxers: %v", err)
	}
	ps := store.NewPersonaStore(testDB)
	if got, _ := ps.Count(ctx); got != int64(boxerCount) {
		t.Fatalf("persona Count = %d, want %d (boxer count)", got, boxerCount)
	}
	var missing int
	if err := testDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM boxers b LEFT JOIN personas p ON p.boxer_id = b.id
		WHERE p.boxer_id IS NULL`).Scan(&missing); err != nil {
		t.Fatalf("count missing personas: %v", err)
	}
	if missing != 0 {
		t.Fatalf("%d boxer(s) have no persona row", missing)
	}

	// Every stored trait is within the inclusive [0,100] bound.
	if _, err := testDB.QueryContext(ctx, `
		SELECT boxer_id FROM personas
		WHERE aggression < 0 OR aggression > 100
		   OR discipline < 0 OR discipline > 100
		   OR ambition   < 0 OR ambition   > 100
		   OR caution    < 0 OR caution    > 100
		   OR potential  < 0 OR potential  > 100`); err != nil {
		t.Fatalf("trait range check: %v", err)
	}
}

func TestSeedPopulation_PersonaMatchesGenerator(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "persona_seed_match", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	const n = 20
	const seed = int64(7)
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, seed); err != nil {
		t.Fatalf("SeedDatabaseWithSeed: %v", err)
	}
	ps := store.NewPersonaStore(testDB)

	rows, err := testDB.QueryContext(ctx, `SELECT boxer_id FROM personas ORDER BY boxer_id`)
	if err != nil {
		t.Fatalf("list personas: %v", err)
	}
	defer rows.Close()

	checked := 0
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got, err := ps.GetByBoxerID(ctx, id)
		if err != nil {
			t.Fatalf("GetByBoxerID(%d): %v", id, err)
		}
		want := seeding.GeneratePersona(seed, id)
		// Compare only the generated fields; created_at/updated_at are wall-clock.
		if got.Archetype != want.Archetype || got.Aggression != want.Aggression ||
			got.Discipline != want.Discipline || got.Ambition != want.Ambition ||
			got.Caution != want.Caution || got.Potential != want.Potential {
			t.Fatalf("stored persona for boxer %d differs from generator:\n got %+v\nwant %+v", id, got, want)
		}
		checked++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no persona rows were seeded")
	}
}
