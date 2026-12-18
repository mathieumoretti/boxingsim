//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// dataNum reads a numeric value out of a world-event data map, tolerating the
// float64/int/int64 forms a JSON round-trip can produce.
func dataNum(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// createNewsFightBoxer inserts a boxer with explicit career stats so the
// pre-fight power-score ranking is known.
func createNewsFightBoxer(t *testing.T, bs *store.BoxerStore, ctx context.Context, userID int, name string, level, wins int, strength float64) int {
	t.Helper()
	b := &model.Boxer{
		UserID:   userID,
		Name:     name,
		Energy:   100.0,
		Health:   100.0,
		Strength: strength,
		Defense:  60.0,
		Agility:  80.0,
		Level:    level,
		Wins:     wins,
	}
	if err := bs.Create(ctx, b); err != nil {
		t.Fatalf("create boxer %s: %v", name, err)
	}
	return b.ID
}

// TestNewsGeneratedAtFightEnd pins the full pipeline: a finished fight that
// hands boxer B the #1 ranking produces exactly one news row (B's world-level
// rank movement), no news for the minor events, and reprocessing the fight
// adds nothing (MAT-192).
func TestNewsGeneratedAtFightEnd(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "news_fight", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	if err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"news_fight_user", "news_fight@example.com", "hashed").Scan(&userID); err != nil {
		t.Fatalf("create test user: %v", err)
	}

	bs := store.NewBoxerStore(testDB)
	// Defender A starts #1: level 2, wins 0 -> power 0*2 + 0 + 2*3 = 6.
	boxerA := createNewsFightBoxer(t, bs, ctx, userID, "Defender A", 2, 0, 70)
	// Challenger B starts #2: level 1, wins 1 -> power 1*2 + 0 + 1*3 = 5.
	// B's higher strength wins the sim, takes a win (power -> 7) and the #1 spot.
	boxerB := createNewsFightBoxer(t, bs, ctx, userID, "Challenger B", 1, 1, 95)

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

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), bs, cfg, boxer.NewBoxerService(bs), nil)
	fightSvc.SetWorldEvents(store.NewWorldEventStore(testDB), store.NewRankingsStore(testDB), world.DefaultImportanceRules)
	lg := logger.New("news_fight_test")
	fightSvc.SetNewsEmitter(news.NewEmitter(store.NewNewsStore(testDB), *lg, world.DefaultImportanceRules))

	// B first: B (boxer1) vs A (boxer2).
	f, err := fightSvc.Schedule(boxerB, boxerA, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight: %v", err)
	}

	wes := store.NewWorldEventStore(testDB)
	ns := store.NewNewsStore(testDB)

	// The fight must be over (winner set) — B's higher strength wins.
	var winner int
	if err := testDB.QueryRowContext(ctx, `SELECT winner_id FROM fights WHERE id = $1`, f.ID).Scan(&winner); err != nil {
		t.Fatalf("look up winner: %v", err)
	}
	if winner != boxerB {
		t.Fatalf("winner = %d, want %d (B's strength 95 should beat A's 70)", winner, boxerB)
	}

	// Exactly one world-level (importance 3) rank_movement to #1 must exist —
	// this is the event that should produce the single news row.
	var targetEventID int64
	events, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List events: %v", err)
	}
	for _, e := range events {
		if e.Type != world.EventRankMovement || e.Importance != world.ImportanceWorld {
			continue
		}
		post, ok := dataNum(e.Data, "post_rank")
		if !ok || post != 1 {
			continue
		}
		if e.ActorID != boxerB {
			t.Errorf("new-#1 rank_movement actor = %d, want %d (B)", e.ActorID, boxerB)
		}
		targetEventID = e.ID
	}
	if targetEventID == 0 {
		t.Fatalf("no rank_movement world event to post_rank 1 for B; got %+v", events)
	}

	// Exactly one news row, referencing that event, with B's pinned headline.
	rows, err := ns.List(ctx, 100, 0)
	if err != nil {
		t.Fatalf("List news: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("news rows = %d, want 1 (minor events must not produce news); got %+v", len(rows), rows)
	}
	if rows[0].WorldEventID != targetEventID {
		t.Errorf("news.world_event_id = %d, want %d (the new-#1 rank_movement)", rows[0].WorldEventID, targetEventID)
	}
	if want := "Challenger B takes the world #1 ranking"; rows[0].Headline != want {
		t.Errorf("news.headline = %q, want %q", rows[0].Headline, want)
	}

	// Reprocessing: the fight is no longer 'scheduled', so a second
	// SimulateFight is a no-op — world_events and news counts must not change.
	eventsBefore := len(events)
	if err := fightSvc.SimulateFight(f.ID); err != nil {
		t.Fatalf("SimulateFight re-run: %v", err)
	}
	eventsAfter, err := wes.List(ctx, store.WorldEventFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("List events after re-run: %v", err)
	}
	if len(eventsAfter) != eventsBefore {
		t.Fatalf("reprocessing changed world_events count: %d -> %d", eventsBefore, len(eventsAfter))
	}
	rowsAfter, err := ns.List(ctx, 100, 0)
	if err != nil {
		t.Fatalf("List news after re-run: %v", err)
	}
	if len(rowsAfter) != 1 {
		t.Fatalf("reprocessing changed news count to %d (want 1)", len(rowsAfter))
	}
}
