package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// TestCleanup_CompetitionEventCancelsScheduledFight verifies that a failed
// competition event older than the threshold cancels its still-scheduled fight
// (MAT-194: competition events now route through the fight cleanup path, same
// as legacy fight_simulate).
func TestCleanup_CompetitionEventCancelsScheduledFight(t *testing.T) {
	testDB, _, _ := setupGoalsTest(t)
	ctx := context.Background()

	eventStore := store.NewScheduledEventStore(testDB)
	fightStore := store.NewFightStore(testDB)

	// Fight still scheduled; event failed and old.
	scheduledTime := time.Now().Add(48 * time.Hour)
	fightID := createFightInDB(t, testDB, ctx, 1, 2, string(model.FightStatusScheduled), scheduledTime)

	var eventID int
	query := `INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed, status, event_data, created_at, processed_at)
		VALUES (1, 'competition', $1, FALSE, 'failed', jsonb_build_object('fight_id', CAST($2 AS int)), NOW() - INTERVAL '200 hours', NOW() - INTERVAL '200 hours') RETURNING id`
	err := testDB.QueryRowContext(ctx, query, scheduledTime, fightID).Scan(&eventID)
	if err != nil {
		t.Fatalf("failed to insert competition event: %v", err)
	}

	svc := NewEventCleanupService(eventStore, fightStore, config.CleanupConfig{AbandonAgeHours: 168}, logger.New("cleanup_competition_test"))
	summary, err := svc.Run(ctx, testDB)
	if err != nil {
		t.Fatalf("cleanup Run: %v", err)
	}

	if summary.FightsCancelled != 1 {
		t.Errorf("expected 1 fight cancelled, got %d (summary: %+v)", summary.FightsCancelled, summary)
	}

	// Fight must now be cancelled with a competition-aware reason.
	f, err := fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		t.Fatalf("get fight: %v", err)
	}
	if string(f.Status) != "cancelled" {
		t.Errorf("expected fight status 'cancelled', got '%s'", f.Status)
	}
	reason, _ := f.Data["cancellation_reason"].(string)
	if reason == "" {
		t.Fatalf("expected cancellation_reason in fight data, got %+v", f.Data)
	}
	if !strings.Contains(reason, "competition event failed") {
		t.Errorf("expected reason to mention 'competition event failed', got %q", reason)
	}

	// Event must be marked completed so it is not reprocessed.
	var status string
	err = testDB.QueryRowContext(ctx, `SELECT status FROM scheduled_events WHERE id = $1`, eventID).Scan(&status)
	if err != nil {
		t.Fatalf("query event status: %v", err)
	}
	if status != "completed" {
		t.Errorf("expected event status 'completed', got '%s'", status)
	}
}
