//go:build integration

package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// setupWorldEventTest creates a fresh migrated database with one boxer and a
// WorldEventStore over it.
func setupWorldEventTest(t *testing.T) (*store.WorldEventStore, *sql.DB, int) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "world_events", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"world_event_user", "world_event@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxerID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "World Event Boxer")
	return store.NewWorldEventStore(testDB), testDB, boxerID
}

// newTestBoxer inserts a boxer and returns its id.
func newTestBoxer(t *testing.T, bs *store.BoxerStore, ctx context.Context, userID int, name string) int {
	t.Helper()
	b := &model.Boxer{
		UserID:   userID,
		Name:     name,
		Energy:   100.0,
		Health:   100.0,
		Strength: 70.0,
		Defense:  60.0,
		Agility:  80.0,
		Level:    5,
	}
	if err := bs.Create(ctx, b); err != nil {
		t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

func TestWorldEventStore_InsertAndList(t *testing.T) {
	svc, _, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	now := time.Now().UTC()
	base := world.Event{
		Type:       world.EventFightResult,
		Importance: world.ImportanceMinor,
		ActorID:    boxerID,
		Data:       map[string]any{"is_knockout": true},
		OccurredAt: now,
	}

	id, err := svc.Insert(ctx, base)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if id <= 0 {
		t.Fatalf("Insert id = %d, want > 0", id)
	}

	// Feed query: bounded, newest first.
	list, err := svc.List(ctx, store.WorldEventFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("List len = %d, want 1", len(list))
	}
	got := list[0]
	if got.Type != world.EventFightResult || got.Importance != world.ImportanceMinor ||
		got.ActorID != boxerID || got.Data["is_knockout"] != true {
		t.Fatalf("row mismatch: %+v", got)
	}
}

func TestWorldEventStore_FilterByBoxerAndType(t *testing.T) {
	svc, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	// A second real boxer (same user) so the users FK holds.
	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, boxerID).Scan(&userID); err != nil {
		t.Fatalf("look up user for second boxer: %v", err)
	}
	otherID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Other Boxer")

	now := time.Now().UTC()
	// Three events: two for boxerID (different types), one for otherID.
	mustInsert := func(e world.Event) {
		if _, err := svc.Insert(ctx, e); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}
	mustInsert(world.Event{Type: world.EventFightResult, Importance: world.ImportanceMinor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventRetirement, Importance: world.ImportanceMajor, ActorID: boxerID, OccurredAt: now})
	mustInsert(world.Event{Type: world.EventRetirement, Importance: world.ImportanceMajor, ActorID: otherID, OccurredAt: now})

	// Filter by boxer (actor OR target) → the two rows for boxerID.
	byBoxer, err := svc.List(ctx, store.WorldEventFilter{BoxerID: boxerID}, 10, 0)
	if err != nil {
		t.Fatalf("List(boxer): %v", err)
	}
	if len(byBoxer) != 2 {
		t.Fatalf("List(boxer) len = %d, want 2", len(byBoxer))
	}

	// Filter by type.
	byType, err := svc.List(ctx, store.WorldEventFilter{Type: world.EventRetirement}, 10, 0)
	if err != nil {
		t.Fatalf("List(type): %v", err)
	}
	if len(byType) != 2 {
		t.Fatalf("List(type) len = %d, want 2", len(byType))
	}

	// Combined: boxer + type → the one retirement row for boxerID.
	both, err := svc.List(ctx, store.WorldEventFilter{BoxerID: boxerID, Type: world.EventRetirement}, 10, 0)
	if err != nil {
		t.Fatalf("List(both): %v", err)
	}
	if len(both) != 1 {
		t.Fatalf("List(both) len = %d, want 1", len(both))
	}
}

func TestWorldEventStore_RejectsInvalidType(t *testing.T) {
	svc, _, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	_, err := svc.Insert(ctx, world.Event{
		Type:       world.EventType("bogus"),
		Importance: world.ImportanceMinor,
		ActorID:    boxerID,
		OccurredAt: time.Now().UTC(),
	})
	if err == nil {
		t.Fatal("expected error for invalid event type, got nil")
	}
}

// TestWorldEventRecordedAtFightEnd verifies that a simulated fight writes a
// fight_result world event linked to the fight, and that reprocessing a
// completed fight does not duplicate the events (MAT-181).
func TestWorldEventRecordedAtFightEnd(t *testing.T) {
	wes, testDB, boxerID := setupWorldEventTest(t)
	ctx := context.Background()

	// A second boxer for the opponent.
	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, boxerID).Scan(&userID); err != nil {
		t.Fatalf("look up user for second boxer: %v", err)
	}
	opponentID := newTestBoxer(t, store.NewBoxerStore(testDB), ctx, userID, "Opponent Boxer")

	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.Fight.Simulation.MaxRounds == 0 {
		cfg.Fight.Simulation = config.FightSimulationConfig{
			Version:          "1.0.0",
			MaxRounds:        12,
			DamageMultiplier: 0.1,
			EvasionThreshold: 0.4,
			EnergyDrain:      10.0,
			ExperienceGain:   50.0,
		}
	}

	boxerStore := store.NewBoxerStore(testDB)
	fightSvc := fight.NewFightService(store.NewFightStore(testDB), boxerStore, cfg, boxer.NewBoxerService(boxerStore), nil)
	fightSvc.SetWorldEvents(store.NewWorldEventStore(testDB), store.NewRankingsStore(testDB), world.DefaultImportanceRules)

	f, err := fightSvc.Schedule(boxerID, opponentID, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}

	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight: %v", err)
	}

	events, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	found := false
	for _, e := range events {
		if e.Type != world.EventFightResult || e.FightID != f.ID {
			continue
		}
		found = true
		if e.ActorID != boxerID && e.ActorID != opponentID {
			t.Errorf("fight_result actor = %d, want %d or %d", e.ActorID, boxerID, opponentID)
		}
		if e.Importance < 1 || e.Importance > 3 {
			t.Errorf("fight_result importance = %d, want 1-3", e.Importance)
		}
	}
	if !found {
		t.Fatalf("no fight_result event recorded for fight %d; got %+v", f.ID, events)
	}

	// Idempotent reprocessing: the fight is no longer 'scheduled', so a second
	// SimulateFight must be a no-op and must not duplicate world events.
	before := len(events)
	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight re-run: %v", err)
	}
	again, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List after re-run: %v", err)
	}
	if len(again) != before {
		t.Fatalf("reprocessing changed world_events count: %d → %d", before, len(again))
	}
}
