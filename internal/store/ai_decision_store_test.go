package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
)

func newRecord(t *testing.T, boxerID domain.BoxerID, action string) ai.DecisionRecord {
	t.Helper()
	snap := ai.Snapshot{Candidates: []ai.Candidate{
		{Action: "a", Utility: 0.5},
		{Action: "b", Utility: 0.5},
	}}
	d, err := ai.Decide(snap, ai.NewRng(7))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := ai.NewDecisionRecord(boxerID, domain.FromTime(time.Unix(100*3600, 0)),
		ai.SubsystemGoals, snap, d)
	if err != nil {
		t.Fatal(err)
	}
	rec.Action = action
	return rec
}

func TestAIDecisionStore_LogAndRead(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewAIDecisionStore(testDB)

	rec := newRecord(t, boxers[0], "b")
	id, err := store.Log(ctx, rec)
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	got, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.BoxerID != rec.BoxerID || got.Subsystem != ai.SubsystemGoals ||
		got.EngineVersion != ai.VersionGoals || got.Seed != rec.Seed || got.Action != "b" {
		t.Fatalf("row mismatch: %+v", got)
	}
	if len(got.Utilities) != 2 || len(got.Inputs) == 0 {
		t.Fatalf("utilities/inputs not persisted: %+v", got)
	}
	if n, _ := store.CountByBoxer(ctx, boxers[0]); n != 1 {
		t.Fatalf("CountByBoxer = %d, want 1", n)
	}
	if list, _ := store.ListByBoxer(ctx, boxers[0], 10, 0); len(list) != 1 {
		t.Fatalf("ListByBoxer len = %d, want 1", len(list))
	}
}

func TestAIDecisionStore_NilMapsPersistEmpty(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewAIDecisionStore(testDB)

	rec := ai.DecisionRecord{
		BoxerID: boxers[0], DecidedAt: domain.FromTime(time.Unix(0, 0)),
		Subsystem: ai.SubsystemGoals, EngineVersion: ai.VersionGoals,
		Seed: 1, Action: "a", // Utilities and Inputs intentionally nil
	}
	id, err := store.Log(ctx, rec)
	if err != nil {
		t.Fatalf("Log with nil maps must succeed: %v", err)
	}
	got, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Utilities) != 0 || len(got.Inputs) != 0 {
		t.Fatalf("nil maps must persist as empty {}, got Utilities=%v Inputs=%v", got.Utilities, got.Inputs)
	}
}

func TestAIDecisionStore_InvalidBoxerID(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	store := NewAIDecisionStore(testDB)
	rec := ai.DecisionRecord{BoxerID: domain.InvalidBoxerID, Subsystem: ai.SubsystemGoals, Action: "a"}
	if _, err := store.Log(context.Background(), rec); !errors.Is(err, ErrInvalidBoxerID) {
		t.Fatalf("want ErrInvalidBoxerID, got %v", err)
	}
}

func TestAIDecisionStore_UnknownSubsystemRejectedByCheck(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewAIDecisionStore(testDB)
	rec := ai.DecisionRecord{BoxerID: boxers[0], Subsystem: ai.Subsystem("bogus"), EngineVersion: "1.0.0", Action: "a"}
	if _, err := store.Log(ctx, rec); err == nil {
		t.Fatal("expected the subsystem CHECK constraint to reject an unknown subsystem")
	}
}

func TestAIDecisionStore_RecordedForTx(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	store := NewAIDecisionStore(testDB)

	goalsRec := ai.DecisionRecord{
		BoxerID: boxers[0], DecidedAt: domain.FromTime(time.Unix(100*3600, 0)),
		Subsystem: ai.SubsystemGoals, EngineVersion: ai.VersionGoals,
		Seed: 1, Action: "post_fight", Inputs: map[string]any{"fight_id": 77},
	}
	if _, err := store.Log(ctx, goalsRec); err != nil {
		t.Fatalf("Log goals record: %v", err)
	}

	devRec := ai.DecisionRecord{
		BoxerID: boxers[1], DecidedAt: domain.FromTime(time.Unix(100*3600, 0)),
		Subsystem: ai.SubsystemDevelopment, EngineVersion: ai.VersionDevelopment,
		Seed: 2, Action: "develop", Inputs: map[string]any{"event_id": 9},
	}
	if _, err := store.Log(ctx, devRec); err != nil {
		t.Fatalf("Log development record: %v", err)
	}

	tx, err := testDB.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	check := func(name, subsystem string, boxerID int, key, value string, want bool) {
		t.Helper()
		got, err := store.RecordedForTx(ctx, tx, subsystem, boxerID, key, value)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want {
			t.Fatalf("%s: RecordedForTx(%q, %d, %q, %q) = %v, want %v", name, subsystem, boxerID, key, value, got, want)
		}
	}

	check("match", "goals", int(boxers[0]), "fight_id", "77", true)
	check("other anchor value", "goals", int(boxers[0]), "fight_id", "78", false)
	check("other subsystem", "development", int(boxers[0]), "fight_id", "77", false)
	check("other boxer", "goals", int(boxers[1]), "fight_id", "77", false)

	// Regression: AlreadyRecordedTx keeps working, and the generalized guard
	// agrees with it for the development subsystem's event_id anchor.
	if got, err := store.AlreadyRecordedTx(ctx, tx, 9); err != nil || !got {
		t.Fatalf("AlreadyRecordedTx(9) = %v (%v), want true", got, err)
	}
	if got, err := store.AlreadyRecordedTx(ctx, tx, 10); err != nil || got {
		t.Fatalf("AlreadyRecordedTx(10) = %v (%v), want false", got, err)
	}
	check("development anchor", "development", int(boxers[1]), "event_id", "9", true)
}

func TestAIDecisionStore_GetByIDNotFound(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	if _, err := NewAIDecisionStore(testDB).GetByID(context.Background(), 99999999); !errors.Is(err, ErrAIDecisionNotFound) {
		t.Fatalf("want ErrAIDecisionNotFound, got %v", err)
	}
}
