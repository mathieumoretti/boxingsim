package store

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// TestCancelAIPendingTx verifies the retirement store hook: cancelling a
// boxer's pending AI events (development + condition) leaves the anchor event
// (excluded), non-AI events (training), already-completed events, and another
// boxer's events untouched.
func TestCancelAIPendingTx(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()

	aiBoxerID := conditionSeedBoxer(t, ctx, testDB)
	otherBoxerID := conditionSeedBoxer(t, ctx, testDB)
	if err := NewPersonaStore(testDB).Upsert(ctx, &model.Persona{
		BoxerID:    aiBoxerID,
		Archetype:  "Brawler",
		Aggression: 80, Discipline: 40, Ambition: 60,
		Caution: 30, Potential: 90,
	}); err != nil {
		t.Fatalf("upsert persona: %v", err)
	}

	s := NewScheduledEventStore(testDB)
	now := time.Now()

	// AI boxer events.
	anchorDev := &model.ScheduledEvent{BoxerID: aiBoxerID, EventType: model.EventTypeDevelopment, EventTime: now.Add(time.Hour), Processed: false}
	if err := s.Create(ctx, anchorDev); err != nil {
		t.Fatalf("create anchor dev: %v", err)
	}
	extraDev := &model.ScheduledEvent{BoxerID: aiBoxerID, EventType: model.EventTypeDevelopment, EventTime: now.Add(2 * time.Hour), Processed: false}
	if err := s.Create(ctx, extraDev); err != nil {
		t.Fatalf("create extra dev: %v", err)
	}
	condEv := &model.ScheduledEvent{BoxerID: aiBoxerID, EventType: model.EventTypeCondition, EventTime: now.Add(3 * time.Hour), Processed: false}
	if err := s.Create(ctx, condEv); err != nil {
		t.Fatalf("create condition: %v", err)
	}
	trainingEv := &model.ScheduledEvent{BoxerID: aiBoxerID, EventType: model.EventTypeTraining, EventTime: now.Add(4 * time.Hour), Processed: false}
	if err := s.Create(ctx, trainingEv); err != nil {
		t.Fatalf("create training: %v", err)
	}
	completedDev := &model.ScheduledEvent{BoxerID: aiBoxerID, EventType: model.EventTypeDevelopment, EventTime: now.Add(-time.Hour), Processed: false}
	if err := s.Create(ctx, completedDev); err != nil {
		t.Fatalf("create completed dev: %v", err)
	}
	if _, err := testDB.ExecContext(ctx,
		"UPDATE scheduled_events SET status = 'completed', processed = TRUE, processed_at = CURRENT_TIMESTAMP WHERE id = $1",
		completedDev.ID); err != nil {
		t.Fatalf("mark completed: %v", err)
	}
	// Other boxer's pending development event (must survive - different boxer).
	otherDev := &model.ScheduledEvent{BoxerID: otherBoxerID, EventType: model.EventTypeDevelopment, EventTime: now.Add(5 * time.Hour), Processed: false}
	if err := s.Create(ctx, otherDev); err != nil {
		t.Fatalf("create other dev: %v", err)
	}

	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := s.CancelAIPendingTx(ctx, tx, aiBoxerID, anchorDev.ID); err != nil {
		_ = tx.Rollback()
		t.Fatalf("CancelAIPendingTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	pending := func(boxerID int, et model.EventType) int {
		evs, err := s.GetPendingByBoxerIDAndType(ctx, domain.BoxerID(boxerID), et)
		if err != nil {
			t.Fatalf("get pending %s: %v", et, err)
		}
		return len(evs)
	}
	statusOf := func(id int) string {
		var st string
		if err := testDB.QueryRowContext(ctx, "SELECT status FROM scheduled_events WHERE id = $1", id).Scan(&st); err != nil {
			t.Fatalf("status of %d: %v", id, err)
		}
		return st
	}

	if got := pending(aiBoxerID, model.EventTypeDevelopment); got != 1 {
		t.Fatalf("pending development (AI) = %d, want 1 (anchor only)", got)
	}
	if got := pending(aiBoxerID, model.EventTypeCondition); got != 0 {
		t.Fatalf("pending condition (AI) = %d, want 0 (cancelled)", got)
	}
	if got := pending(aiBoxerID, model.EventTypeTraining); got != 1 {
		t.Fatalf("pending training (AI) = %d, want 1 (non-AI kept)", got)
	}
	if got := pending(otherBoxerID, model.EventTypeDevelopment); got != 1 {
		t.Fatalf("pending development (other boxer) = %d, want 1 (untouched)", got)
	}

	if st := statusOf(anchorDev.ID); st != "pending" {
		t.Fatalf("anchor dev status = %q, want pending (excluded)", st)
	}
	if st := statusOf(extraDev.ID); st == "pending" || st == "processing" {
		t.Fatalf("extra dev status = %q, want cancelled (failed)", st)
	}
	if st := statusOf(condEv.ID); st == "pending" || st == "processing" {
		t.Fatalf("condition status = %q, want cancelled (failed)", st)
	}
	if st := statusOf(trainingEv.ID); st != "pending" {
		t.Fatalf("training status = %q, want pending (kept)", st)
	}
	if st := statusOf(completedDev.ID); st != "completed" {
		t.Fatalf("completed dev status = %q, want completed (untouched)", st)
	}
	if st := statusOf(otherDev.ID); st != "pending" {
		t.Fatalf("other dev status = %q, want pending (untouched)", st)
	}
}
