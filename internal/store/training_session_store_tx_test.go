package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// trainingTypeForTest returns a real training type ID (the schema seeds a few).
func trainingTypeForTest(t *testing.T, ctx context.Context, testDB *sql.DB) int {
	t.Helper()
	types, err := NewTrainingTypeStore(testDB).GetAll(ctx)
	if err != nil {
		t.Fatalf("GetAll training types: %v", err)
	}
	if len(types) == 0 {
		t.Fatal("no training types seeded")
	}
	return types[0].ID
}

// sessionCompletionTime returns a non-nil *time.Time four hours out.
func sessionCompletionTime() *time.Time {
	tm := time.Now().Add(4 * time.Hour)
	return &tm
}

// TestTrainingSessionCreateTxCommit verifies that a session inserted via
// CreateTx becomes visible to other readers once the caller's transaction is
// committed, and that the generated ID is populated.
func TestTrainingSessionCreateTxCommit(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxerID := conditionSeedBoxer(t, ctx, testDB)
	typeID := trainingTypeForTest(t, ctx, testDB)

	ts := NewTrainingSessionStore(testDB)
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	sess := &model.TrainingSession{
		BoxerID:                 boxerID,
		TrainingTypeID:          typeID,
		DurationHours:           4,
		ScheduledCompletionTime: sessionCompletionTime(),
	}
	if err := ts.CreateTx(ctx, tx, sess); err != nil {
		_ = tx.Rollback()
		t.Fatalf("CreateTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if sess.ID == 0 {
		t.Fatal("CreateTx did not populate the session ID")
	}

	pend, err := ts.GetPendingByBoxerID(ctx, domain.BoxerID(boxerID))
	if err != nil {
		t.Fatalf("GetPendingByBoxerID: %v", err)
	}
	if len(pend) != 1 {
		t.Fatalf("expected 1 pending session after commit, got %d", len(pend))
	}
}

// TestTrainingSessionCreateTxRollback verifies that a session inserted via
// CreateTx is not visible once the caller's transaction is rolled back.
func TestTrainingSessionCreateTxRollback(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxerID := conditionSeedBoxer(t, ctx, testDB)
	typeID := trainingTypeForTest(t, ctx, testDB)

	ts := NewTrainingSessionStore(testDB)
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	sess := &model.TrainingSession{
		BoxerID:                 boxerID,
		TrainingTypeID:          typeID,
		DurationHours:           4,
		ScheduledCompletionTime: sessionCompletionTime(),
	}
	if err := ts.CreateTx(ctx, tx, sess); err != nil {
		_ = tx.Rollback()
		t.Fatalf("CreateTx: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}

	pend, err := ts.GetPendingByBoxerID(ctx, domain.BoxerID(boxerID))
	if err != nil {
		t.Fatalf("GetPendingByBoxerID: %v", err)
	}
	if len(pend) != 0 {
		t.Fatalf("expected 0 pending sessions after rollback, got %d", len(pend))
	}
}
