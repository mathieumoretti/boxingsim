package service

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// restSeedBoxer creates a test user and boxer, returning the boxer ID.
func restSeedBoxer(t *testing.T, ctx context.Context, testDB *sql.DB) int {
	t.Helper()
	var uid int
	if err := testDB.QueryRowContext(ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid); err != nil {
		t.Fatalf("create user: %v", err)
	}
	b := &model.Boxer{
		UserID: uid,
		Name:   "RestTestBoxer",
		Health: 100, Energy: 100,
		Strength: 70, Defense: 60, Agility: 80,
		Level: 1,
	}
	if err := store.NewBoxerStore(testDB).Create(ctx, b); err != nil {
		t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

// TestScheduleRestEmitsEvent pins the shared rest primitive: ScheduleRest creates
// exactly one pending rest scheduled_event for the boxer, timed at the caller's
// game-time end, carrying rest_hours plus any extra data.
func TestScheduleRestEmitsEvent(t *testing.T) {
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "recovery_service_rest", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()

	ctx := context.Background()
	boxerID := restSeedBoxer(t, ctx, testDB)

	boxerStore := store.NewBoxerStore(testDB)
	testLogger := logger.New("recovery_rest_test")

	es := store.NewScheduledEventStore(testDB)
	rs := NewRecoveryService(boxerStore, nil, testLogger, testDB)
	rs.SetScheduledEventStore(es)

	// event_time is a TIMESTAMP (no-tz) wall-clock game-time column, so compare
	// wall-clock values, not absolute instants. Truncate to microsecond precision
	// (the column's native resolution) to keep the round-trip exact.
	at := time.Now().Add(8 * time.Hour).Truncate(time.Microsecond)
	if err := rs.ScheduleRest(ctx, domain.BoxerID(boxerID), 6, at, map[string]any{"training_id": 42}); err != nil {
		t.Fatalf("ScheduleRest: %v", err)
	}

	evs, err := es.GetPendingByBoxerIDAndType(ctx, domain.BoxerID(boxerID), model.EventTypeRest)
	if err != nil {
		t.Fatalf("GetPendingByBoxerIDAndType: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("want 1 rest event, got %d", len(evs))
	}
	const wall = "2006-01-02 15:04:05.000000"
	if evs[0].EventTime.Format(wall) != at.Format(wall) {
		t.Fatalf("event_time %v != at %v (wall-clock %q vs %q)", evs[0].EventTime, at, evs[0].EventTime.Format(wall), at.Format(wall))
	}
	m := evs[0].EventData.ToMap()
	if m["rest_hours"] != float64(6) || m["training_id"] != float64(42) {
		t.Fatalf("event_data = %v, want rest_hours=6 and training_id=42", m)
	}
}
