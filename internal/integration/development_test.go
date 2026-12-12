//go:build integration

package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
)

// setupDevelopmentTest creates a fresh migrated database with an AI boxer
// (persona + age) and a DevelopmentService over it.
func setupDevelopmentTest(t *testing.T) (*service.DevelopmentService, *sql.DB, domain.BoxerID) {
	t.Helper()
	testDB, _ := db.FreshDatabaseWithMigrations(t, "development", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"development_user", "development@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxer := &model.Boxer{
		UserID:   userID,
		Name:     "Development AI Boxer",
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
	return newDevelopmentService(t, testDB), testDB, domain.BoxerID(boxer.ID)
}

func newDevelopmentService(t *testing.T, testDB *sql.DB) *service.DevelopmentService {
	t.Helper()
	return service.NewDevelopmentService(
		testDB,
		store.NewBoxerStore(testDB),
		store.NewTrainingSessionStore(testDB),
		store.NewPersonaStore(testDB),
		store.NewScheduledEventStore(testDB),
		7*24*time.Hour, // MAT-183 default: weekly period
		3.0,            // MAT-183 default: max delta per stat
		*logger.New("development_test"),
	)
}

// makeAIBoxer gives the boxer an age (as of now) and a persona.
func makeAIBoxer(t *testing.T, testDB *sql.DB, boxerID int, age int, potential, discipline, ambition float64) {
	t.Helper()
	ctx := context.Background()
	if _, err := testDB.ExecContext(ctx,
		`UPDATE boxers SET age = $2, age_as_of = NOW() WHERE id = $1`, boxerID, age); err != nil {
		t.Fatalf("set boxer age: %v", err)
	}
	err := store.NewPersonaStore(testDB).Upsert(ctx, &model.Persona{
		BoxerID:    boxerID,
		Archetype:  "grinder",
		Aggression: 50,
		Discipline: discipline,
		Ambition:   ambition,
		Caution:    50,
		Potential:  potential,
	})
	if err != nil {
		t.Fatalf("upsert persona: %v", err)
	}
}

// insertDevEvent creates a past-due development event for the boxer and
// returns it with its assigned ID.
func insertDevEvent(t *testing.T, testDB *sql.DB, boxerID int, at time.Time) *model.ScheduledEvent {
	t.Helper()
	event := &model.ScheduledEvent{
		BoxerID:   boxerID,
		EventType: model.EventTypeDevelopment,
		EventTime: at,
		Status:    model.EventStatusPending,
	}
	if err := store.NewScheduledEventStore(testDB).Create(context.Background(), event); err != nil {
		t.Fatalf("create development event: %v", err)
	}
	return event
}

func readStats(t *testing.T, testDB *sql.DB, boxerID int) (float64, float64, float64) {
	t.Helper()
	var strength, defense, agility float64
	err := testDB.QueryRowContext(context.Background(),
		"SELECT strength, defense, agility FROM boxers WHERE id = $1", boxerID).
		Scan(&strength, &defense, &agility)
	if err != nil {
		t.Fatalf("read stats: %v", err)
	}
	return strength, defense, agility
}

func countDevDecisions(t *testing.T, testDB *sql.DB, boxerID int) int {
	t.Helper()
	var n int
	err := testDB.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'development'`, boxerID).
		Scan(&n)
	if err != nil {
		t.Fatalf("count decisions: %v", err)
	}
	return n
}

func TestDevelopment_YoungBoxerGrows(t *testing.T) {
	svc, testDB, boxerID := setupDevelopmentTest(t)
	makeAIBoxer(t, testDB, int(boxerID), 19, 90, 80, 80)

	event := insertDevEvent(t, testDB, int(boxerID), time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC))
	s, d, a := readStats(t, testDB, int(boxerID))
	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}

	ns, nd, na := readStats(t, testDB, int(boxerID))
	if ns <= s || nd <= d || na <= a {
		t.Fatalf("young boxer should grow all stats: %v/%v/%v -> %v/%v/%v", s, d, a, ns, nd, na)
	}
}

func TestDevelopment_VeteranDeclines(t *testing.T) {
	svc, testDB, boxerID := setupDevelopmentTest(t)
	makeAIBoxer(t, testDB, int(boxerID), 39, 30, 50, 50)

	event := insertDevEvent(t, testDB, int(boxerID), time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC))
	s, d, a := readStats(t, testDB, int(boxerID))
	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}

	ns, nd, na := readStats(t, testDB, int(boxerID))
	if ns >= s || nd >= d || na >= a {
		t.Fatalf("veteran should decline all stats: %v/%v/%v -> %v/%v/%v", s, d, a, ns, nd, na)
	}
}

func TestDevelopment_LogsDecisionAndChainsNextEvent(t *testing.T) {
	svc, testDB, boxerID := setupDevelopmentTest(t)
	makeAIBoxer(t, testDB, int(boxerID), 19, 90, 80, 80)

	eventTime := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	event := insertDevEvent(t, testDB, int(boxerID), eventTime)
	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}

	// Exactly one forensic log row with the expected stamps.
	if n := countDevDecisions(t, testDB, int(boxerID)); n != 1 {
		t.Fatalf("development decision rows = %d, want 1", n)
	}
	var version, action string
	err := testDB.QueryRowContext(context.Background(),
		`SELECT engine_version, action FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'development'`,
		int(boxerID)).Scan(&version, &action)
	if err != nil {
		t.Fatalf("read decision row: %v", err)
	}
	if version != "1.0.0" || action != "evaluate" {
		t.Fatalf("decision stamps = %q / %q, want 1.0.0 / evaluate", version, action)
	}

	// The next evaluation is chained at event_time + period. (The original
	// event is excluded: ProcessEvent leaves its status to the
	// EventProcessor, so it may still read as pending here.)
	var next time.Time
	err = testDB.QueryRowContext(context.Background(), `
		SELECT event_time FROM scheduled_events
		WHERE boxer_id = $1 AND event_type = 'development' AND status IN ('pending', 'processing')
		AND event_time > $2
		ORDER BY event_time ASC LIMIT 1`, int(boxerID), eventTime).Scan(&next)
	if err != nil {
		t.Fatalf("next chained event missing: %v", err)
	}
	if !next.Equal(eventTime.Add(7 * 24 * time.Hour)) {
		t.Fatalf("next event time = %v, want %v", next, eventTime.Add(7*24*time.Hour))
	}
}

func TestDevelopment_ReprocessIsIdempotent(t *testing.T) {
	svc, testDB, boxerID := setupDevelopmentTest(t)
	makeAIBoxer(t, testDB, int(boxerID), 19, 90, 80, 80)

	event := insertDevEvent(t, testDB, int(boxerID), time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC))
	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("first ProcessEvent: %v", err)
	}
	s1, d1, a1 := readStats(t, testDB, int(boxerID))

	// Crash-recovery style reprocess of the same event.
	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("reprocess ProcessEvent: %v", err)
	}
	s2, d2, a2 := readStats(t, testDB, int(boxerID))
	if s1 != s2 || d1 != d2 || a1 != a2 {
		t.Fatalf("reprocess changed stats: %v/%v/%v -> %v/%v/%v", s1, d1, a1, s2, d2, a2)
	}
	if n := countDevDecisions(t, testDB, int(boxerID)); n != 1 {
		t.Fatalf("development decision rows after reprocess = %d, want 1", n)
	}

	// And the chain was not doubled: exactly one pending development event
	// scheduled after the original one. (The original event itself stays in
	// whatever state the caller left it in — marking it completed is the
	// EventProcessor's job, not ProcessEvent's.)
	var pending int
	eventTime := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	if err := testDB.QueryRowContext(context.Background(), `
		SELECT COUNT(*) FROM scheduled_events
		WHERE boxer_id = $1 AND event_type = 'development' AND status IN ('pending', 'processing')
		AND event_time > $2`,
		int(boxerID), eventTime).Scan(&pending); err != nil {
		t.Fatalf("count pending: %v", err)
	}
	if pending != 1 {
		t.Fatalf("chained pending development events = %d, want 1", pending)
	}
}

func TestDevelopment_EnsureEventsIdempotent(t *testing.T) {
	_, testDB, boxerID := setupDevelopmentTest(t)
	makeAIBoxer(t, testDB, int(boxerID), 19, 90, 80, 80)

	ctx := context.Background()
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	svc := newDevelopmentService(t, testDB)

	first, err := svc.EnsureEvents(ctx, now)
	if err != nil {
		t.Fatalf("first EnsureEvents: %v", err)
	}
	if first != 1 {
		t.Fatalf("first EnsureEvents created = %d, want 1", first)
	}
	second, err := svc.EnsureEvents(ctx, now)
	if err != nil {
		t.Fatalf("second EnsureEvents: %v", err)
	}
	if second != 0 {
		t.Fatalf("second EnsureEvents created = %d, want 0 (idempotent)", second)
	}

	// The created event fires within one period of now, staggered by boxer id.
	var eventTime time.Time
	err = testDB.QueryRowContext(ctx, `
		SELECT event_time FROM scheduled_events
		WHERE boxer_id = $1 AND event_type = 'development'`, int(boxerID)).Scan(&eventTime)
	if err != nil {
		t.Fatalf("read created event: %v", err)
	}
	if eventTime.Before(now) || eventTime.After(now.Add(7*24*time.Hour)) {
		t.Fatalf("created event time %v outside [now, now+period]", eventTime)
	}
}

func TestDevelopment_NonAIBoxerIsNoop(t *testing.T) {
	svc, testDB, boxerID := setupDevelopmentTest(t)
	// No persona, no age set: a player boxer.
	event := insertDevEvent(t, testDB, int(boxerID), time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC))
	s, d, a := readStats(t, testDB, int(boxerID))

	if err := svc.ProcessEvent(context.Background(), event); err != nil {
		t.Fatalf("ProcessEvent on non-AI boxer: %v", err)
	}
	ns, nd, na := readStats(t, testDB, int(boxerID))
	if ns != s || nd != d || na != a {
		t.Fatalf("non-AI boxer stats changed: %v/%v/%v -> %v/%v/%v", s, d, a, ns, nd, na)
	}
	if n := countDevDecisions(t, testDB, int(boxerID)); n != 0 {
		t.Fatalf("non-AI boxer decision rows = %d, want 0", n)
	}
}
