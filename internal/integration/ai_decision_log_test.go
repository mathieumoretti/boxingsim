//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
)

// setupDecisionLogTest creates a fresh migrated database with one
// user-owned boxer and a DecisionService over it.
func setupDecisionLogTest(t *testing.T) (*service.DecisionService, *sql.DB, domain.BoxerID) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "ai_decision_log", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"ai_decision_user", "ai_decision@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxer := &model.Boxer{
		UserID:   userID,
		Name:     "AI Decision Boxer",
		Energy:   100.0,
		Health:   100.0,
		Strength: 70.0,
		Defense:  60.0,
		Agility:  80.0,
		Level:    5,
	}
	if err := store.NewBoxerStore(testDB).Create(ctx, boxer); err != nil {
		t.Fatalf("create test boxer: %v", err)
	}
	return service.NewDecisionService(testDB), testDB, domain.BoxerID(boxer.ID)
}

// testRecord assembles a reference decision record for the boxer.
func testRecord(t *testing.T, boxerID domain.BoxerID) ai.DecisionRecord {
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
	return rec
}

func TestDecisionService_RecordCommitsEffectAndLog(t *testing.T) {
	svc, db, boxerID := setupDecisionLogTest(t)
	ctx := context.Background()

	rec := testRecord(t, boxerID)
	err := svc.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE boxers SET energy = 42 WHERE id = $1", int(boxerID))
		return err
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	// Effect committed:
	var energy float64
	if err := db.QueryRowContext(ctx, "SELECT energy FROM boxers WHERE id = $1", int(boxerID)).Scan(&energy); err != nil || energy != 42 {
		t.Fatalf("energy = %v (err %v), want 42", energy, err)
	}
	// Log committed, with matching stamps:
	decisions := store.NewAIDecisionStore(db)
	list, err := decisions.ListByBoxer(ctx, boxerID, 10, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListByBoxer len = %d (err %v), want 1", len(list), err)
	}
	row := list[0]
	if row.Subsystem != rec.Subsystem || row.EngineVersion != rec.EngineVersion ||
		row.Seed != rec.Seed || row.Action != rec.Action {
		t.Fatalf("stored row mismatch: %+v", row)
	}
}

func TestDecisionService_RecordRollsBackEffectAndLog(t *testing.T) {
	svc, db, boxerID := setupDecisionLogTest(t)
	ctx := context.Background()

	rec := testRecord(t, boxerID)
	var before float64
	db.QueryRowContext(ctx, "SELECT energy FROM boxers WHERE id = $1", int(boxerID)).Scan(&before)

	err := svc.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "UPDATE boxers SET energy = 42 WHERE id = $1", int(boxerID)); e != nil {
			return e
		}
		return errors.New("boom: forced rollback")
	})
	if err == nil {
		t.Fatal("expected the effect's error to propagate")
	}
	var after float64
	db.QueryRowContext(ctx, "SELECT energy FROM boxers WHERE id = $1", int(boxerID)).Scan(&after)
	if after != before {
		t.Fatalf("energy changed from %v to %v on rollback", before, after)
	}
	if n, _ := store.NewAIDecisionStore(db).CountByBoxer(ctx, boxerID); n != 0 {
		t.Fatalf("orphan ai_decisions row(s) = %d, want 0", n)
	}
}

func TestDecisionService_ConcurrentRecords(t *testing.T) {
	svc, db, boxerID := setupDecisionLogTest(t)
	ctx := context.Background()

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := testRecord(t, boxerID)
			rec.Action = fmt.Sprintf("action-%d", i) // distinct rows, no shared-row write
			if err := svc.RecordDecision(ctx, rec); err != nil {
				errs <- err
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RecordDecision: %v", err)
	}
	if got, _ := store.NewAIDecisionStore(db).CountByBoxer(ctx, boxerID); got != n {
		t.Fatalf("CountByBoxer = %d, want %d", got, n)
	}
}
