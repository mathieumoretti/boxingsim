//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/seeding"
	"github.com/mormm/boxing/internal/store"
)

func TestSeedPopulation_WritesAgePerAIBoxer(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "age_seed", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	const n = 25
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, 1); err != nil {
		t.Fatalf("SeedDatabaseWithSeed: %v", err)
	}

	var boxerCount int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM boxers`).Scan(&boxerCount); err != nil {
		t.Fatalf("count boxers: %v", err)
	}
	if boxerCount == 0 {
		t.Fatal("no boxers were seeded")
	}

	var outOfRange int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM boxers WHERE age < 17 OR age > 40`).Scan(&outOfRange); err != nil {
		t.Fatalf("count out-of-range ages: %v", err)
	}
	if outOfRange != 0 {
		t.Fatalf("%d boxer(s) have age outside [17, 40]", outOfRange)
	}

	var missingAsOf int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM boxers WHERE age_as_of IS NULL`).Scan(&missingAsOf); err != nil {
		t.Fatalf("count missing age_as_of: %v", err)
	}
	if missingAsOf != 0 {
		t.Fatalf("%d boxer(s) have NULL age_as_of", missingAsOf)
	}
}

func TestSeedPopulation_AgeMatchesGenerator(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "age_seed_match", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	const n = 20
	const seed = int64(7)
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, seed); err != nil {
		t.Fatalf("SeedDatabaseWithSeed: %v", err)
	}

	// Every stored age must equal the deterministic generator output for that
	// boxer's stored level and record (wins/losses/draws are 0 for seeded boxers).
	rows, err := testDB.QueryContext(ctx, `SELECT id, level, wins, losses, draws, age FROM boxers ORDER BY id`)
	if err != nil {
		t.Fatalf("list boxers: %v", err)
	}
	defer rows.Close()

	checked := 0
	firstID := 0
	for rows.Next() {
		var id, level, wins, losses, draws, age int
		if err := rows.Scan(&id, &level, &wins, &losses, &draws, &age); err != nil {
			t.Fatal(err)
		}
		want := seeding.GenerateAge(seed, id, level, wins+losses+draws)
		if age != want {
			t.Fatalf("boxer %d: stored age %d, generator gives %d (level %d, record %d-%d-%d)",
				id, age, want, level, wins, losses, draws)
		}
		if firstID == 0 {
			firstID = id
		}
		checked++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no boxers were seeded")
	}

	// API contract (acceptance criterion "API returns age/stage after
	// regeneration"): GET /boxers/{id} returns age and career_stage for an AI boxer.
	h := handler.NewBoxerHandler(store.NewBoxerStore(testDB), nil, store.NewPersonaStore(testDB), store.NewGoalStore(testDB), testDB, 0)
	req := httptest.NewRequest(http.MethodGet, "/boxers/"+strconv.Itoa(firstID), nil)
	w := httptest.NewRecorder()
	h.GetBoxer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GetBoxer status = %d, body: %s", w.Code, w.Body.String())
	}
	var resp model.BoxerResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode boxer response: %v", err)
	}
	if resp.Age == nil {
		t.Fatal("API age is nil for an AI boxer")
	}
	if *resp.Age < 17 || *resp.Age > 40 {
		t.Fatalf("API age %d outside [17, 40]", *resp.Age)
	}
	if resp.CareerStage == nil {
		t.Fatal("API career_stage is nil for an AI boxer")
	}
	switch *resp.CareerStage {
	case "rookie", "rising", "contender", "established", "veteran":
	default:
		t.Fatalf("unexpected career stage %q", *resp.CareerStage)
	}
}

func TestSeedPopulation_ReSeedDoesNotReAge(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "age_seed_reseed", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	const n = 15
	const seed = int64(1)
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, seed); err != nil {
		t.Fatalf("SeedDatabaseWithSeed: %v", err)
	}

	loadAges := func() map[int]int {
		rows, err := testDB.QueryContext(ctx, `SELECT id, age FROM boxers ORDER BY id`)
		if err != nil {
			t.Fatalf("snapshot ages: %v", err)
		}
		defer rows.Close()
		ages := map[int]int{}
		for rows.Next() {
			var id, age int
			if err := rows.Scan(&id, &age); err != nil {
				t.Fatal(err)
			}
			ages[id] = age
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return ages
	}

	snapshot := loadAges()
	if len(snapshot) == 0 {
		t.Fatal("no boxers were seeded")
	}

	// Re-run the seed. The idempotent path (skip-by-name) never rewrites an
	// existing boxer, so every pre-existing boxer must keep its exact age.
	// Note: generated names are unseeded per run (seeding/nameGenerator), so a
	// re-run is allowed to ADD boxers; what must never change is the age of a
	// boxer that already existed.
	if err := db.SeedDatabaseWithSeed(testDB, "population", n, seed); err != nil {
		t.Fatalf("re-seed: %v", err)
	}

	after := loadAges()
	for id, wantAge := range snapshot {
		gotAge, ok := after[id]
		if !ok {
			t.Fatalf("boxer %d disappeared after re-seed", id)
		}
		if gotAge != wantAge {
			t.Fatalf("boxer %d age changed on re-seed: %d -> %d", id, wantAge, gotAge)
		}
	}
}
