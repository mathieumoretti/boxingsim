package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// conditionSeedUser creates a test user and returns its ID.
func conditionSeedUser(t *testing.T, ctx context.Context, testDB *sql.DB) int {
	t.Helper()
	var uid int
	err := testDB.QueryRowContext(ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return uid
}

// conditionSeedBoxer creates a user and a boxer, returning the boxer ID.
func conditionSeedBoxer(t *testing.T, ctx context.Context, testDB *sql.DB) int {
	t.Helper()
	b := &model.Boxer{
		UserID: conditionSeedUser(t, ctx, testDB),
		Name:   "CondTestBoxer",
		Health: 100, Energy: 100,
		Strength: 70, Defense: 60, Agility: 80,
		Level: 1,
	}
	if err := NewBoxerStore(testDB).Create(ctx, b); err != nil {
		t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

// TestEnsureConditionEventsIdempotent seeds one AI boxer (with a persona) and
// one player boxer (no persona), then verifies the condition top-up creates a
// pending event for the AI boxer only and is idempotent on a second call.
func TestEnsureConditionEventsIdempotent(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()

	aiBoxerID := conditionSeedBoxer(t, ctx, testDB)
	conditionSeedBoxer(t, ctx, testDB) // player boxer, no persona

	if err := NewPersonaStore(testDB).Upsert(ctx, &model.Persona{
		BoxerID:    aiBoxerID,
		Archetype:  "Brawler",
		Aggression: 80, Discipline: 40, Ambition: 60,
		Caution: 30, Potential: 90,
	}); err != nil {
		t.Fatalf("upsert persona: %v", err)
	}

	s := NewScheduledEventStore(testDB)

	n1, err := s.EnsureConditionEvents(ctx, time.Now(), 12*time.Hour)
	if err != nil {
		t.Fatalf("EnsureConditionEvents #1: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first ensure created %d events, want 1 (AI boxer only)", n1)
	}

	n2, err := s.EnsureConditionEvents(ctx, time.Now(), 12*time.Hour)
	if err != nil {
		t.Fatalf("EnsureConditionEvents #2: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second ensure created %d events, want 0 (idempotent)", n2)
	}
}

// TestScheduleConditionNextTxInserts verifies the self-chaining insert lands a
// pending condition event for the boxer inside the caller's transaction.
func TestScheduleConditionNextTxInserts(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxerID := conditionSeedBoxer(t, ctx, testDB)

	s := NewScheduledEventStore(testDB)
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	at := time.Now().Add(6 * time.Hour)
	if err := s.ScheduleConditionNextTx(ctx, tx, boxerID, at); err != nil {
		_ = tx.Rollback()
		t.Fatalf("ScheduleConditionNextTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	events, err := s.GetPendingByBoxerIDAndType(ctx, domain.BoxerID(boxerID), model.EventTypeCondition)
	if err != nil {
		t.Fatalf("GetPendingByBoxerIDAndType: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 pending condition event, got %d", len(events))
	}
}
