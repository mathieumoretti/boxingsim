package store

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/model"
)

func TestGoalStore_InsertAndGetActive(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewGoalStore(testDB)

	rank := model.Goal{
		Type:     "rank_target",
		Params:   map[string]any{"criterion": "overall", "rank": 10},
		Priority: 0.9,
	}
	id1, err := store.Insert(ctx, int(boxers[0]), rank, time.Now())
	if err != nil {
		t.Fatalf("Insert boxer0: %v", err)
	}
	if id1 <= 0 {
		t.Fatalf("Insert returned id %d, want > 0", id1)
	}
	if _, err := store.Insert(ctx, int(boxers[1]), model.Goal{Type: "record_target", Params: map[string]any{"wins": 20}, Priority: 0.7}, time.Now()); err != nil {
		t.Fatalf("Insert boxer1: %v", err)
	}

	got, err := store.GetActive(ctx, int(boxers[0]))
	if err != nil {
		t.Fatalf("GetActive: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("GetActive = %d goals, want 1", len(got))
	}
	if got[0].Type != "rank_target" || got[0].Status != model.GoalActive {
		t.Fatalf("goal mismatch: %+v", got[0])
	}
	if got[0].Params["rank"] != float64(10) {
		t.Fatalf("params roundtrip = %v", got[0].Params)
	}
	if n, err := store.CountActive(ctx, int(boxers[0])); err != nil || n != 1 {
		t.Fatalf("CountActive = %d (%v), want 1", n, err)
	}
}

func TestGoalStore_ResolveTx(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewGoalStore(testDB)

	id, err := store.Insert(ctx, int(boxers[0]), model.Goal{Type: "rank_target", Params: map[string]any{"rank": 10}}, time.Now())
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}

	now := time.Now()
	tx, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := store.ResolveTx(ctx, tx, id, model.GoalAchieved, "reached rank 10", now); err != nil {
		t.Fatalf("ResolveTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	got, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Status != model.GoalAchieved || got.ResolvedAt == nil || *got.ResolutionNote != "reached rank 10" {
		t.Fatalf("resolved goal mismatch: %+v", got)
	}
	if n, _ := store.CountActive(ctx, int(boxers[0])); n != 0 {
		t.Fatalf("CountActive = %d, want 0", n)
	}

	// One-shot: resolving an already-resolved goal must fail.
	tx2, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin2: %v", err)
	}
	if err := store.ResolveTx(ctx, tx2, id, model.GoalAbandoned, "again", now); err == nil {
		_ = tx2.Rollback()
		t.Fatal("second ResolveTx succeeded, want error (one-shot lifecycle)")
	}
	_ = tx2.Rollback()
}

// A goal written through the production path must be visible to the API's
// freshness filter at world-clock game time (the world clock runs ahead of
// the wall clock) — no re-stamping. Regression for the final-review C1:
// wall-clock created_at made every production-inserted goal invisible to
// GetActiveFresh in production.
func TestGoalStore_Insert_VisibleAtWorldClockGameTime(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewGoalStore(testDB)

	gt, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, testDB)
	if err != nil || gt.IsZero() {
		t.Fatalf("read world clock: %v", err)
	}
	if _, err := store.Insert(ctx, int(boxers[0]), model.Goal{Type: "record_target", Params: map[string]any{"wins": 5}, Priority: 0.8}, gt); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	fresh, err := store.GetActiveFresh(ctx, int(boxers[0]), gt, 30*24*time.Hour)
	if err != nil {
		t.Fatalf("GetActiveFresh: %v", err)
	}
	if len(fresh) != 1 {
		t.Fatalf("GetActiveFresh at world-clock game time = %d goals, want 1 (production-path insert must be visible without re-stamping)", len(fresh))
	}
}

func TestGoalStore_GetActiveFreshFiltersExpired(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewGoalStore(testDB)

	id, err := store.Insert(ctx, int(boxers[0]), model.Goal{Type: "win_streak_target", Params: map[string]any{"streak": 3}}, time.Now())
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	// Age the goal 31 days past the 30-day max-age window.
	old := time.Now().Add(-31 * 24 * time.Hour)
	if _, err := testDB.ExecContext(ctx, `UPDATE goals SET created_at = $1 WHERE id = $2`, old, id); err != nil {
		t.Fatalf("age goal: %v", err)
	}

	now := time.Now()
	all, err := store.GetActive(ctx, int(boxers[0]))
	if err != nil || len(all) != 1 {
		t.Fatalf("GetActive = %d (%v), want 1", len(all), err)
	}
	fresh, err := store.GetActiveFresh(ctx, int(boxers[0]), now, 30*24*time.Hour)
	if err != nil {
		t.Fatalf("GetActiveFresh: %v", err)
	}
	if len(fresh) != 0 {
		t.Fatalf("GetActiveFresh = %d goals, want 0 (expired)", len(fresh))
	}
}
