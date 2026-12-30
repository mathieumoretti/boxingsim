//go:build integration

package integration

import (
	"context"
	"database/sql"
	"sort"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

var mmFixedNow = domain.FromTime(time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC))

// newMatchmakingSvc wires the full MatchmakingService on an isolated test DB.
func newMatchmakingSvc(t *testing.T, database *sql.DB) *service.MatchmakingService {
	t.Helper()
	return service.NewMatchmakingService(
		database,
		store.NewBoxerStore(database),
		store.NewPersonaStore(database),
		store.NewGoalStore(database),
		store.NewFightStore(database),
		store.NewRankingsStore(database),
		store.NewSetbackStore(database),
		world.DefaultImportanceRules.UpsetMinRankGap,
		*logger.New("matchmaking_integration_test"),
	)
}

func freshMMDatabase(t *testing.T) *sql.DB {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "mm_integration", true)
	if testDB == nil {
		t.Skip("FreshDatabaseWithMigrations returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	return testDB
}

// TestMatchmaking_PopulationReplay pins the MAT-189 determinism contract on a
// seeded population: every outcome (select or skip) leaves a matchmaking
// decision row, selections are valid (not self, within ±10 levels), and
// replaying the same game time reproduces every selection.
func TestMatchmaking_PopulationReplay(t *testing.T) {
	database := freshMMDatabase(t)
	ctx := context.Background()

	if err := db.SeedDatabaseWithSeed(database, "population", 10, 42); err != nil {
		t.Fatalf("seed population: %v", err)
	}
	boxers, err := store.NewBoxerStore(database).ListAI(ctx, "")
	if err != nil {
		t.Fatalf("list AI boxers: %v", err)
	}
	if len(boxers) < 6 {
		t.Fatalf("seeded %d AI boxers, want at least 6", len(boxers))
	}
	ids := make([]int, 0, len(boxers))
	level := map[int]int{}
	for _, b := range boxers {
		ids = append(ids, b.ID)
		level[b.ID] = b.Level
	}
	sort.Ints(ids)

	svc := newMatchmakingSvc(t, database)
	first, err := svc.RunBatch(ctx, ids, mmFixedNow, 0)
	if err != nil {
		t.Fatalf("first RunBatch: %v", err)
	}
	if len(first) != len(ids) {
		t.Fatalf("first RunBatch: %d outcomes, want %d", len(first), len(ids))
	}

	checkOutcomes := func(runName string, outcomes []service.Outcome) map[int]service.Outcome {
		t.Helper()
		byID := map[int]service.Outcome{}
		for _, o := range outcomes {
			byID[o.BoxerID] = o
			if o.Reason == "" {
				t.Fatalf("%s: boxer %d has an empty reason", runName, o.BoxerID)
			}
			var count int
			if err := database.QueryRow(`
				SELECT COUNT(*) FROM ai_decisions
				WHERE boxer_id = $1 AND subsystem = 'matchmaking' AND decided_at_game_time = $2`,
				o.BoxerID, mmFixedNow.AsTime()).Scan(&count); err != nil {
				t.Fatalf("%s: count decision row for %d: %v", runName, o.BoxerID, err)
			}
			if count == 0 {
				t.Fatalf("%s: no matchmaking decision row at %v for boxer %d (reason %q)",
					runName, mmFixedNow, o.BoxerID, o.Reason)
			}
			if o.OpponentID != 0 {
				if o.OpponentID == o.BoxerID {
					t.Fatalf("%s: boxer %d selected itself", runName, o.BoxerID)
				}
				ol, ok := level[o.OpponentID]
				if !ok {
					t.Fatalf("%s: opponent %d is not in the AI roster", runName, o.OpponentID)
				}
				diff := level[o.BoxerID] - ol
				if diff < 0 {
					diff = -diff
				}
				if diff > 10 {
					t.Fatalf("%s: boxer %d picked opponent %d, %d levels away (>10)",
						runName, o.BoxerID, o.OpponentID, diff)
				}
			}
		}
		return byID
	}
	firstByID := checkOutcomes("first run", first)

	// Replay: the same game time must reproduce every selection.
	second, err := svc.RunBatch(ctx, ids, mmFixedNow, 0)
	if err != nil {
		t.Fatalf("second RunBatch: %v", err)
	}
	secondByID := checkOutcomes("replay", second)
	for boxerID, o := range firstByID {
		if o.OpponentID == 0 {
			continue
		}
		if secondByID[boxerID].OpponentID != o.OpponentID {
			t.Fatalf("replay changed boxer %d's selection: %d -> %d",
				boxerID, o.OpponentID, secondByID[boxerID].OpponentID)
		}
	}
}

// TestMatchmaking_PlayerBoxerPersonaIsAISignal pins the design's "is AI"
// signal: persona row presence, not ownership. A player-owned boxer with a
// persona is treated as AI and selects; without a persona it skips "not_ai".
func TestMatchmaking_PlayerBoxerPersonaIsAISignal(t *testing.T) {
	database := freshMMDatabase(t)
	ctx := context.Background()

	createUser := func(username string) int {
		var id int
		err := database.QueryRow(`
			INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			VALUES ($1, $1 || '@example.com', 'hashed', NOW(), NOW())
			RETURNING id`, username).Scan(&id)
		if err != nil {
			t.Fatalf("create user %s: %v", username, err)
		}
		return id
	}
	createBoxer := func(owner int, name string) int {
		var id int
		err := database.QueryRow(`
			INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level, fatigue_score)
			VALUES ($1, $2, 0, 0, 100, 100, 70, 60, 80, 10, 0)
			RETURNING id`, owner, name).Scan(&id)
		if err != nil {
			t.Fatalf("create boxer %q: %v", name, err)
		}
		return id
	}

	playerA := createUser("mm_player_a")
	playerB := createUser("mm_player_b")
	subject := createBoxer(playerA, "MM PlayerAI")
	candidate := createBoxer(playerB, "MM PlayerOpp")
	bare := createBoxer(playerA, "MM PlayerBare")

	addPersona := func(boxerID int) {
		if err := store.NewPersonaStore(database).Upsert(ctx, &model.Persona{
			BoxerID: boxerID, Archetype: "grinder",
			Aggression: 50, Discipline: 60, Ambition: 70, Caution: 50, Potential: 80,
		}); err != nil {
			t.Fatalf("upsert persona %d: %v", boxerID, err)
		}
	}
	addPersona(subject)
	addPersona(candidate)
	if _, err := store.NewGoalStore(database).Insert(ctx, subject, model.Goal{
		Type: "rank_target", Params: map[string]any{"criterion": "overall", "rank": 5}, Priority: 1.0,
	}, time.Now()); err != nil {
		t.Fatalf("insert goal: %v", err)
	}

	svc := newMatchmakingSvc(t, database)

	// (a) player-owned with a persona: treated as AI, selects the candidate.
	outcome, err := svc.Run(ctx, subject, mmFixedNow)
	if err != nil {
		t.Fatalf("Run(%d): %v", subject, err)
	}
	if outcome.OpponentID != candidate {
		t.Fatalf("OpponentID = %d, want %d (persona is the AI signal, not ownership)",
			outcome.OpponentID, candidate)
	}

	// (b) player-owned without a persona: skipped as "not_ai".
	bareOutcome, err := svc.Run(ctx, bare, mmFixedNow)
	if err != nil {
		t.Fatalf("Run(%d): %v", bare, err)
	}
	if bareOutcome.OpponentID != 0 {
		t.Fatalf("bare player boxer selected opponent %d, want 0", bareOutcome.OpponentID)
	}
	if bareOutcome.Reason != "not_ai" {
		t.Fatalf("bare player boxer Reason = %q, want not_ai", bareOutcome.Reason)
	}
}
