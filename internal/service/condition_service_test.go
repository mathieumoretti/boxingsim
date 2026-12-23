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

// condHarness wires a ConditionService over an isolated test DB with one AI
// boxer (has a persona) and one player boxer (no persona).
type condHarness struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	svc      *ConditionService
	es       *store.ScheduledEventStore
	ts       *store.TrainingSessionStore
	boxer    *store.BoxerStore
	aiID     int
	playerID int
}

// condBoxer creates a test user + fresh boxer (high energy, low fatigue, no
// forced state) and returns the boxer ID.
func (h *condHarness) condBoxer(name string) int {
	h.t.Helper()
	var uid int
	if err := h.db.QueryRowContext(h.ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid); err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	b := &model.Boxer{
		UserID: uid, Name: name,
		Health: 100, Energy: 100,
		Strength: 70, Defense: 60, Agility: 80,
		Level: 1,
	}
	if err := h.boxer.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

// buildConditionService wires a ConditionService over the isolated test DB.
func buildConditionService(t *testing.T) *condHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "condition_service", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	h := &condHarness{
		t:     t,
		ctx:   ctx,
		db:    testDB,
		boxer: store.NewBoxerStore(testDB),
		es:    store.NewScheduledEventStore(testDB),
		ts:    store.NewTrainingSessionStore(testDB),
	}

	testLogger := logger.New("condition_service_test")
	rs := NewRecoveryService(h.boxer, nil, testLogger, testDB)
	rs.SetScheduledEventStore(h.es)

	h.svc = NewConditionService(
		testDB,
		h.boxer,
		store.NewPersonaStore(testDB),
		h.es,
		h.ts,
		store.NewTrainingTypeStore(testDB),
		store.NewFightStore(testDB),
		store.NewGoalStore(testDB),
		rs,
		12*time.Hour, // interval
		8.0,          // maxTrainHours
		4,            // minRestHours
		24,           // maxRestHours
		30.0,         // trainEnergyFloor
		24.0,         // fightLeadHours
		*testLogger,
	)

	h.playerID = h.condBoxer("CondPlayer")
	h.aiID = h.condBoxer("CondAI")

	// Make the AI boxer an AI: give it a persona (high drive → it trains).
	ps := store.NewPersonaStore(testDB)
	if err := ps.Upsert(h.ctx, &model.Persona{
		BoxerID:    h.aiID,
		Archetype:  "disciplined",
		Aggression: 50,
		Discipline: 90,
		Ambition:   85,
		Caution:    60,
		Potential:  70,
	}); err != nil {
		t.Fatalf("upsert persona: %v", err)
	}
	return h
}

// seedConditionEvent creates a pending 'condition' scheduled_event and returns it.
func (h *condHarness) seedConditionEvent(boxerID int) *model.ScheduledEvent {
	h.t.Helper()
	ev := &model.ScheduledEvent{
		BoxerID:   boxerID,
		EventType: model.EventTypeCondition,
		EventTime: time.Now().Add(time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(h.ctx, ev); err != nil {
		h.t.Fatalf("seed condition event: %v", err)
	}
	return ev
}

// seedPendingSession creates one pending training session (FK-valid type) for the boxer.
func (h *condHarness) seedPendingSession(boxerID int) {
	h.t.Helper()
	tts := store.NewTrainingTypeStore(h.db)
	types, err := tts.GetAll(h.ctx)
	if err != nil || len(types) == 0 {
		h.t.Fatalf("need training types: err=%v n=%d", err, len(types))
	}
	comp := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	sess := &model.TrainingSession{
		BoxerID:                 boxerID,
		TrainingTypeID:          types[0].ID,
		DurationHours:           2.0,
		PlannedStrengthGain:     types[0].StrengthGainFactor * 2.0,
		PlannedDefenseGain:      types[0].DefenseGainFactor * 2.0,
		PlannedAgilityGain:      types[0].AgilityGainFactor * 2.0,
		ScheduledCompletionTime: &comp,
	}
	if err := h.ts.Create(h.ctx, sess); err != nil {
		h.t.Fatalf("seed pending session: %v", err)
	}
}

// setFatigue overrides the boxer's fatigue_score (drives the engine's rest branch).
func (h *condHarness) setFatigue(boxerID int, score float64) {
	h.t.Helper()
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET fatigue_score = $1 WHERE id = $2`, score, boxerID); err != nil {
		h.t.Fatalf("set fatigue: %v", err)
	}
}

// pendingSessions counts the boxer's pending training sessions.
func (h *condHarness) pendingSessions(boxerID int) int {
	h.t.Helper()
	sess, err := h.ts.GetPendingByBoxerID(h.ctx, domain.BoxerID(boxerID))
	if err != nil {
		h.t.Fatalf("get pending sessions: %v", err)
	}
	return len(sess)
}

// pendingRests counts the boxer's pending rest events.
func (h *condHarness) pendingRests(boxerID int) int {
	h.t.Helper()
	evs, err := h.es.GetPendingByBoxerIDAndType(h.ctx, domain.BoxerID(boxerID), model.EventTypeRest)
	if err != nil {
		h.t.Fatalf("get pending rest: %v", err)
	}
	return len(evs)
}

// countDecisionRows counts the boxer's decision-log rows for a subsystem.
func (h *condHarness) countDecisionRows(boxerID int, subsystem string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1 AND subsystem = $2`,
		boxerID, subsystem).Scan(&n); err != nil {
		h.t.Fatalf("count decision rows: %v", err)
	}
	return n
}

// TestNonAIBoxerIsNoop: a boxer with no persona is skipped entirely — no
// decision-log row, no effect.
func TestNonAIBoxerIsNoop(t *testing.T) {
	h := buildConditionService(t)
	ev := h.seedConditionEvent(h.playerID)
	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if n := h.countDecisionRows(h.playerID, "condition"); n != 0 {
		t.Fatalf("player boxer must not get a condition log row, got %d", n)
	}
}

// TestAntiDupGateForcesIdle: with an already-pending session, the anti-dup
// gate forces Idle so no second session is created.
func TestAntiDupGateForcesIdle(t *testing.T) {
	h := buildConditionService(t)
	h.seedPendingSession(h.aiID)
	ev := h.seedConditionEvent(h.aiID)
	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if got := h.pendingSessions(h.aiID); got != 1 {
		t.Fatalf("anti-dup gate: expected 1 pending session, got %d", got)
	}
}

// TestTrainCreatesOneSessionAndChains: a fresh, well-conditioned AI boxer
// schedules exactly one training session and chains the next condition event.
func TestTrainCreatesOneSessionAndChains(t *testing.T) {
	h := buildConditionService(t)
	ev := h.seedConditionEvent(h.aiID)
	before := h.pendingSessions(h.aiID)
	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if got := h.pendingSessions(h.aiID); got != before+1 {
		t.Fatalf("train effect did not add exactly one session: before=%d after=%d", before, got)
	}
	nxt, err := h.es.GetPendingByBoxerIDAndType(h.ctx, domain.BoxerID(h.aiID), model.EventTypeCondition)
	if err != nil {
		t.Fatalf("GetPendingByBoxerIDAndType: %v", err)
	}
	if len(nxt) < 1 {
		t.Fatal("expected a chained next condition event")
	}
}

// TestRestScheduledAtEndOfWindow: an exhausted boxer schedules a rest event
// whose event_time is the decision time plus the rest duration.
func TestRestScheduledAtEndOfWindow(t *testing.T) {
	h := buildConditionService(t)
	h.setFatigue(h.aiID, 95) // trigger the rest branch (>= exhaustion threshold 80)
	referenceTime := time.Now().Add(48 * time.Hour).Truncate(time.Microsecond)
	ev := h.seedConditionEvent(h.aiID)
	ev.EventTime = referenceTime
	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	evs, err := h.es.GetPendingByBoxerIDAndType(h.ctx, domain.BoxerID(h.aiID), model.EventTypeRest)
	if err != nil {
		t.Fatalf("GetPendingByBoxerIDAndType: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("want 1 rest event, got %d", len(evs))
	}
	hoursVal, ok := evs[0].EventData.ToMap()["rest_hours"].(float64)
	if !ok {
		t.Fatalf("rest_hours missing or not a number: %v", evs[0].EventData.ToMap())
	}
	hours := int(hoursVal)
	want := referenceTime.Add(time.Duration(hours) * time.Hour)

	// event_time is a TIMESTAMP (no-tz) wall-clock column, so compare
	// wall-clock values, not absolute instants.
	const wall = "2006-01-02 15:04:05.000000"
	if evs[0].EventTime.Format(wall) != want.Format(wall) {
		t.Fatalf("rest event_time %v != decision+hours %v (wall %q vs %q)",
			evs[0].EventTime, want, evs[0].EventTime.Format(wall), want.Format(wall))
	}
}

// TestReprocessingIsIdempotent: reprocessing the same event row (crash
// recovery) must not duplicate a session, a rest, or a decision-log row.
func TestReprocessingIsIdempotent(t *testing.T) {
	h := buildConditionService(t)
	ev := h.seedConditionEvent(h.aiID)
	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("first: %v", err)
	}
	sessions := h.pendingSessions(h.aiID)
	rests := h.pendingRests(h.aiID)
	logs := h.countDecisionRows(h.aiID, "condition")

	if err := h.svc.ProcessEvent(h.ctx, ev); err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := h.pendingSessions(h.aiID); got != sessions {
		t.Fatalf("reprocessing duplicated a training session: %d -> %d", sessions, got)
	}
	if got := h.pendingRests(h.aiID); got != rests {
		t.Fatalf("reprocessing duplicated a rest event: %d -> %d", rests, got)
	}
	if got := h.countDecisionRows(h.aiID, "condition"); got != logs {
		t.Fatalf("reprocessing added a second log row: %d -> %d", logs, got)
	}
}
