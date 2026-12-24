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

// condMgrEnv wires the full MAT-186 condition manager over an isolated test DB,
// driving decisions through the worker-parity EventProcessor (Task 6 routing):
// the store top-up/chain (Task 2), the shared rest primitive (Task 4), and the
// atomic/idempotent condition service (Task 5). One AI boxer (has a persona)
// and one player boxer (no persona) are seeded.
type condMgrEnv struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	es       *store.ScheduledEventStore
	ts       *store.TrainingSessionStore
	boxer    *store.BoxerStore
	svc      *service.ConditionService
	proc     *service.EventProcessor
	aiID     int
	playerID int
}

// newCondMgrEnv builds a fresh condition-manager harness on an isolated DB and
// seeds one AI boxer (persona) and one player boxer. Skips when Postgres is
// unavailable, mirroring the other integration harnesses.
func newCondMgrEnv(t *testing.T) *condMgrEnv {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "condition_manager", true)
	if testDB == nil {
		t.Skip("FreshDatabaseWithMigrations returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	lt := logger.New("condition_manager_test")

	boxerStore := store.NewBoxerStore(testDB)
	es := store.NewScheduledEventStore(testDB)
	ts := store.NewTrainingSessionStore(testDB)

	// Shared rest primitive (Task 4) - the same instance the worker uses.
	rs := service.NewRecoveryService(boxerStore, nil, lt, testDB)
	rs.SetScheduledEventStore(es)

	fatigueSvc := service.NewFatigueService(boxerStore, lt)
	// nil fightService is safe: condition events never touch the fight path.
	proc := service.NewEventProcessor(es, boxerStore, nil, fatigueSvc, rs, *lt)

	svc := service.NewConditionService(
		testDB,
		boxerStore,
		store.NewPersonaStore(testDB),
		es,
		ts,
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
		*lt,
	)
	proc.SetConditionService(svc)

	env := &condMgrEnv{
		t:     t,
		ctx:   ctx,
		db:    testDB,
		es:    es,
		ts:    ts,
		boxer: boxerStore,
		svc:   svc,
		proc:  proc,
	}

	env.playerID = env.makeBoxer("CondMgrPlayer")
	env.aiID = env.makeBoxer("CondMgrAI")

	if err := store.NewPersonaStore(testDB).Upsert(ctx, &model.Persona{
		BoxerID:    env.aiID,
		Archetype:  "disciplined",
		Aggression: 50,
		Discipline: 90,
		Ambition:   85,
		Caution:    60,
		Potential:  70,
	}); err != nil {
		t.Fatalf("upsert persona for AI boxer: %v", err)
	}
	return env
}

// makeBoxer creates a user + boxer and returns the boxer id.
func (e *condMgrEnv) makeBoxer(name string) int {
	e.t.Helper()
	var uid int
	if err := e.db.QueryRowContext(e.ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid); err != nil {
		e.t.Fatalf("create user: %v", err)
	}
	b := &model.Boxer{
		UserID: uid, Name: name,
		Health: 100, Energy: 100,
		Strength: 70, Defense: 60, Agility: 80,
		Level: 1,
	}
	if err := e.boxer.Create(e.ctx, b); err != nil {
		e.t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

// pendingConditionFor counts a boxer's pending 'condition' events.
func (e *condMgrEnv) pendingConditionFor(boxerID int) int {
	e.t.Helper()
	evs, err := e.es.GetPendingByBoxerIDAndType(e.ctx, domain.BoxerID(boxerID), model.EventTypeCondition)
	if err != nil {
		e.t.Fatalf("get pending condition events: %v", err)
	}
	return len(evs)
}

// firstPendingConditionEvent returns the boxer's (single) pending condition event.
func (e *condMgrEnv) firstPendingConditionEvent(boxerID int) *model.ScheduledEvent {
	e.t.Helper()
	evs, err := e.es.GetPendingByBoxerIDAndType(e.ctx, domain.BoxerID(boxerID), model.EventTypeCondition)
	if err != nil {
		e.t.Fatalf("get pending condition event: %v", err)
	}
	if len(evs) == 0 {
		e.t.Fatalf("no pending condition event for boxer %d", boxerID)
	}
	return evs[0]
}

// pendingSessionsFor counts a boxer's pending training sessions.
func (e *condMgrEnv) pendingSessionsFor(boxerID int) int {
	e.t.Helper()
	sess, err := e.ts.GetPendingByBoxerID(e.ctx, domain.BoxerID(boxerID))
	if err != nil {
		e.t.Fatalf("get pending sessions: %v", err)
	}
	return len(sess)
}

// pendingRestsFor counts a boxer's pending rest events.
func (e *condMgrEnv) pendingRestsFor(boxerID int) int {
	e.t.Helper()
	evs, err := e.es.GetPendingByBoxerIDAndType(e.ctx, domain.BoxerID(boxerID), model.EventTypeRest)
	if err != nil {
		e.t.Fatalf("get pending rest events: %v", err)
	}
	return len(evs)
}

// conditionLogRowsFor counts the boxer's condition decision-log rows.
func (e *condMgrEnv) conditionLogRowsFor(boxerID int) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.ctx,
		`SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'condition'`,
		boxerID).Scan(&n); err != nil {
		e.t.Fatalf("count condition decision rows: %v", err)
	}
	return n
}

// setForcedRest puts the boxer on forced rest for 72h - safely beyond the max
// top-up stagger (mod(id, 12h) <= 11h) so the event's decision time is always
// within the forced-rest window.
func (e *condMgrEnv) setForcedRest(boxerID int) {
	e.t.Helper()
	until := time.Now().Add(72 * time.Hour).Truncate(time.Microsecond)
	if _, err := e.db.ExecContext(e.ctx,
		`UPDATE boxers SET forced_rest_until = $1 WHERE id = $2`, until, boxerID); err != nil {
		e.t.Fatalf("set forced rest: %v", err)
	}
}

// TestAIBoxerSchedulesPlanAndNoDuplicates is the MAT-186 acceptance test:
// the top-up creates exactly one condition event for the AI boxer (never the
// player boxer); processing it yields a pending train-or-rest plan; reprocessing
// the same row (worker restart / re-delivery) creates nothing new; and exactly
// one condition decision-log row exists for the AI boxer.
func TestAIBoxerSchedulesPlanAndNoDuplicates(t *testing.T) {
	e := newCondMgrEnv(t)
	aiID, playerID := e.aiID, e.playerID

	// 1. Top-up creates exactly one condition event - for the AI boxer only.
	n, err := e.svc.EnsureEvents(e.ctx, time.Now())
	if err != nil {
		t.Fatalf("EnsureEvents: %v", err)
	}
	if n != 1 {
		t.Fatalf("top-up created %d condition events, want 1", n)
	}
	if got := e.pendingConditionFor(aiID); got != 1 {
		t.Fatalf("AI boxer has %d pending condition events, want 1", got)
	}
	if got := e.pendingConditionFor(playerID); got != 0 {
		t.Fatalf("player boxer has %d pending condition events, want 0", got)
	}

	// 2. Process it via the worker-parity event processor; the boxer gains a plan.
	ev := e.firstPendingConditionEvent(aiID)
	if err := e.proc.ProcessScheduledEvent(e.ctx, ev); err != nil {
		t.Fatalf("process condition event: %v", err)
	}
	sessions := e.pendingSessionsFor(aiID)
	rests := e.pendingRestsFor(aiID)
	if sessions == 0 && rests == 0 {
		t.Fatal("AI boxer scheduled neither a training session nor a rest event")
	}

	// 3. Reprocess the SAME event row (worker restart / re-delivery): no dup.
	if err := e.proc.ProcessScheduledEvent(e.ctx, ev); err != nil {
		t.Fatalf("reprocess condition event: %v", err)
	}
	if got := e.pendingSessionsFor(aiID); got != sessions {
		t.Fatalf("reprocessing duplicated training sessions: %d -> %d", sessions, got)
	}
	if got := e.pendingRestsFor(aiID); got != rests {
		t.Fatalf("reprocessing duplicated rest events: %d -> %d", rests, got)
	}

	// 4. Exactly one condition decision-log row for the AI boxer (player has none).
	if got := e.conditionLogRowsFor(aiID); got != 1 {
		t.Fatalf("expected exactly 1 condition log row for AI boxer, got %d", got)
	}
	if got := e.conditionLogRowsFor(playerID); got != 0 {
		t.Fatalf("player boxer must have 0 condition log rows, got %d", got)
	}
}

// TestForcedRestBoxerIsIdle is the MAT-186 forced-rest acceptance test: an AI
// boxer on forced rest is evaluated as Idle - processing its condition event
// must not stack a training session or a rest event on top of the forced rest.
func TestForcedRestBoxerIsIdle(t *testing.T) {
	e := newCondMgrEnv(t)
	aiID := e.aiID

	e.setForcedRest(aiID)

	// Top-up still creates the AI boxer's condition event (it is scheduled).
	n, err := e.svc.EnsureEvents(e.ctx, time.Now())
	if err != nil {
		t.Fatalf("EnsureEvents: %v", err)
	}
	if n != 1 {
		t.Fatalf("top-up created %d condition events, want 1", n)
	}

	// Processing while on forced rest yields Idle: no new session or rest.
	ev := e.firstPendingConditionEvent(aiID)
	beforeS, beforeR := e.pendingSessionsFor(aiID), e.pendingRestsFor(aiID)
	if err := e.proc.ProcessScheduledEvent(e.ctx, ev); err != nil {
		t.Fatalf("process condition event: %v", err)
	}
	if got := e.pendingSessionsFor(aiID); got != beforeS {
		t.Fatalf("forced-rest boxer gained a training session: %d -> %d", beforeS, got)
	}
	if got := e.pendingRestsFor(aiID); got != beforeR {
		t.Fatalf("forced-rest boxer gained a rest event: %d -> %d", beforeR, got)
	}
	// The Idle decision is still logged once for auditability.
	if got := e.conditionLogRowsFor(aiID); got != 1 {
		t.Fatalf("forced-rest Idle decision should be logged once, got %d", got)
	}
}
