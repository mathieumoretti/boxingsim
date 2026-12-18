//go:build integration

package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// setupNewsEmitTest creates a fresh migrated database with two boxers and the
// stores an Emitter test needs.
func setupNewsEmitTest(t *testing.T) (*store.WorldEventStore, *store.NewsStore, *sql.DB, int, int) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "news_emit", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"news_emit_user", "news_emit@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	bs := store.NewBoxerStore(testDB)
	boxerA := newTestBoxer(t, bs, ctx, userID, "Emit Alpha")
	boxerB := newTestBoxer(t, bs, ctx, userID, "Emit Beta")
	return store.NewWorldEventStore(testDB), store.NewNewsStore(testDB), testDB, boxerA, boxerB
}

func TestEmitTx_MinorSkipped(t *testing.T) {
	weStore, ns, testDB, boxerA, _ := setupNewsEmitTest(t)
	ctx := context.Background()

	event := world.Event{
		Type:       world.EventGoalAchieved,
		Importance: world.ImportanceMinor,
		ActorID:    boxerA,
		Data:       map[string]any{"goal_type": "rival", "note": ""},
		OccurredAt: time.Now().UTC(),
	}
	eventID, err := weStore.Insert(ctx, event)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}

	em := news.NewEmitter(ns, *logger.New("news_emit_test"), world.ImportanceRules{})
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	err = em.EmitTx(ctx, tx, eventID, event)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("EmitTx on minor event: %v, want nil (skipped)", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("news rows = %d, want 0 for a minor event", len(list))
	}
}

func TestEmitTx_MajorPersisted(t *testing.T) {
	weStore, ns, testDB, boxerA, boxerB := setupNewsEmitTest(t)
	ctx := context.Background()

	// Truncate to a precision Postgres timestamp (microseconds) holds exactly,
	// so PublishedAt round-trips equal to OccurredAt.
	now := time.Now().UTC().Truncate(time.Second)
	event := world.Event{
		Type:       world.EventUpset,
		Importance: world.ImportanceMajor,
		ActorID:    boxerA,
		TargetID:   boxerB,
		Data:       map[string]any{"winner_pre_rank": 15, "loser_pre_rank": 11, "rank_gap": 4},
		OccurredAt: now,
	}
	eventID, err := weStore.Insert(ctx, event)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}

	em := news.NewEmitter(ns, *logger.New("news_emit_test"), world.ImportanceRules{})
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := em.EmitTx(ctx, tx, eventID, event); err != nil {
		_ = tx.Rollback()
		t.Fatalf("EmitTx on major event: %v, want nil", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("news rows = %d, want 1", len(list))
	}
	row := list[0]

	want, ok := news.Generate(event, news.Context{
		Boxers: map[int]news.BoxerFacts{
			boxerA: {Name: "Emit Alpha"},
			boxerB: {Name: "Emit Beta"},
		},
	})
	if !ok {
		t.Fatal("Generate on the fixture event: want ok, got false")
	}
	if row.WorldEventID != eventID {
		t.Errorf("WorldEventID = %d, want %d", row.WorldEventID, eventID)
	}
	if row.Headline != want.Headline {
		t.Errorf("Headline = %q, want %q", row.Headline, want.Headline)
	}
	if row.Importance != world.ImportanceMajor {
		t.Errorf("Importance = %d, want %d", int(row.Importance), int(world.ImportanceMajor))
	}
	if !row.PublishedAt.Equal(now) {
		t.Errorf("PublishedAt = %v, want %v (event.OccurredAt)", row.PublishedAt, now)
	}
}

func TestEmitTx_MissingBoxerSkips(t *testing.T) {
	weStore, ns, testDB, boxerA, boxerB := setupNewsEmitTest(t)
	ctx := context.Background()

	event := world.Event{
		Type:       world.EventUpset,
		Importance: world.ImportanceMajor,
		ActorID:    boxerA,
		TargetID:   boxerB,
		Data:       map[string]any{"winner_pre_rank": 15, "loser_pre_rank": 11, "rank_gap": 4},
		OccurredAt: time.Now().UTC(),
	}
	eventID, err := weStore.Insert(ctx, event)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}

	// Both boxer rows are removed (world_events FKs are ON DELETE SET NULL),
	// so the emitter must skip instead of failing.
	if _, err := testDB.ExecContext(ctx, `DELETE FROM boxers WHERE id IN ($1, $2)`, boxerA, boxerB); err != nil {
		t.Fatalf("delete boxers: %v", err)
	}

	em := news.NewEmitter(ns, *logger.New("news_emit_test"), world.ImportanceRules{})
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	err = em.EmitTx(ctx, tx, eventID, event)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("EmitTx with missing boxer facts: %v, want nil (skipped)", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("news rows = %d, want 0 when boxer facts are missing", len(list))
	}
}

func TestEmitTx_Rollback(t *testing.T) {
	weStore, ns, testDB, boxerA, boxerB := setupNewsEmitTest(t)
	ctx := context.Background()

	event := world.Event{
		Type:       world.EventUpset,
		Importance: world.ImportanceMajor,
		ActorID:    boxerA,
		TargetID:   boxerB,
		Data:       map[string]any{"winner_pre_rank": 15, "loser_pre_rank": 11, "rank_gap": 4},
		OccurredAt: time.Now().UTC(),
	}

	em := news.NewEmitter(ns, *logger.New("news_emit_test"), world.ImportanceRules{})
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	eventID, err := weStore.InsertTx(ctx, tx, event)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("InsertTx event: %v", err)
	}
	if err := em.EmitTx(ctx, tx, eventID, event); err != nil {
		_ = tx.Rollback()
		t.Fatalf("EmitTx: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	var events int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM world_events`).Scan(&events); err != nil {
		t.Fatalf("count world_events: %v", err)
	}
	if events != 0 {
		t.Errorf("world_events rows = %d, want 0 after rollback", events)
	}
	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("news rows = %d, want 0 after rollback", len(list))
	}
}

func TestEmitTx_RespectsConfiguredTopN(t *testing.T) {
	weStore, ns, testDB, boxerA, _ := setupNewsEmitTest(t)
	ctx := context.Background()

	// A #6 -> #5 movement. Under the ADR default band (top 10) this is
	// mid-pack and renders no news; under a configured top-5 band it is a
	// top-5 entry and must render the "top 5" headline. This pins the emitter
	// to the rules it was constructed with, not to world.DefaultImportanceRules.
	event := world.Event{
		Type:       world.EventRankMovement,
		Importance: world.ImportanceMajor,
		ActorID:    boxerA,
		Data:       map[string]any{"pre_rank": 6, "post_rank": 5},
		OccurredAt: time.Now().UTC(),
	}
	eventID, err := weStore.Insert(ctx, event)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}

	em := news.NewEmitter(ns, *logger.New("news_emit_test"), world.ImportanceRules{RankMovementTopN: 5})
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := em.EmitTx(ctx, tx, eventID, event); err != nil {
		_ = tx.Rollback()
		t.Fatalf("EmitTx: %v, want nil", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	list, err := ns.List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("news rows = %d, want 1 (#6->#5 enters a configured top-5 band)", len(list))
	}
	want := "Emit Alpha climbs into the top 5 at #5"
	if list[0].Headline != want {
		t.Errorf("Headline = %q, want %q (band must come from the configured rules)", list[0].Headline, want)
	}
}
