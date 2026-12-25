package service

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// retHarness wires a RetirementService over an isolated test DB with one AI
// boxer (has a persona) and one opponent boxer (no persona) that wins the AI
// boxer's fights.
type retHarness struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	svc   *RetirementService
	es    *store.ScheduledEventStore
	boxer *store.BoxerStore
	fs    *store.FightStore
	aiID  int
	oppID int
}

func (h *retHarness) newBoxer(name string) int {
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

// buildRetirementService wires a RetirementService over an isolated test DB.
func buildRetirementService(t *testing.T) *retHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "retirement_service", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	h := &retHarness{
		t:     t,
		ctx:   ctx,
		db:    testDB,
		boxer: store.NewBoxerStore(testDB),
		es:    store.NewScheduledEventStore(testDB),
		fs:    store.NewFightStore(testDB),
	}

	testLogger := logger.New("retirement_service_test")
	h.svc = NewRetirementService(
		testDB,
		h.boxer,
		store.NewPersonaStore(testDB),
		h.fs,
		store.NewGoalStore(testDB),
		store.NewRankingsStore(testDB),
		h.es,
		world.ImportanceRules{UpsetMinRankGap: 3, RankMovementTopN: 10, WorldTopN: 3},
		*testLogger,
	)
	h.svc.SetWorldEvents(store.NewWorldEventStore(testDB))

	h.oppID = h.newBoxer("RetOpp")
	h.aiID = h.newBoxer("RetAI")

	// Make the AI boxer an AI: low-ambition persona → 4-loss retirement ceiling
	// (ambitionBonus(20)=0), healthy (no burnout), young (age 21 default, no
	// age rule), no goal (no goal rule). Only the losing-streak rule can fire.
	ps := store.NewPersonaStore(testDB)
	if err := ps.Upsert(h.ctx, &model.Persona{
		BoxerID:    h.aiID,
		Archetype:  "disciplined",
		Aggression: 50,
		Discipline: 70,
		Ambition:   20,
		Caution:    60,
		Potential:  70,
	}); err != nil {
		h.t.Fatalf("upsert persona: %v", err)
	}
	return h
}

// seedLoss inserts a completed fight in which the AI boxer lost to the
// opponent (winner_id = opponent, a win/draw would end a streak).
func (h *retHarness) seedLoss(scheduledTime time.Time) {
	h.t.Helper()
	fid, err := h.fs.Create(h.ctx, domain.BoxerID(h.aiID), domain.BoxerID(h.oppID), &scheduledTime, 12)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	opp := h.oppID
	if _, err := h.db.ExecContext(h.ctx,
		"UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW() WHERE id = $2",
		opp, int(fid)); err != nil {
		h.t.Fatalf("mark loss: %v", err)
	}
}

// seedDevelopmentEvent creates a pending 'development' scheduled_event.
func (h *retHarness) seedDevelopmentEvent() *model.ScheduledEvent {
	h.t.Helper()
	ev := &model.ScheduledEvent{
		BoxerID:   h.aiID,
		EventType: model.EventTypeDevelopment,
		EventTime: time.Now().Add(time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(h.ctx, ev); err != nil {
		h.t.Fatalf("seed development event: %v", err)
	}
	return ev
}

func (h *retHarness) seedConditionEvent() {
	h.t.Helper()
	ev := &model.ScheduledEvent{
		BoxerID:   h.aiID,
		EventType: model.EventTypeCondition,
		EventTime: time.Now().Add(2 * time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(h.ctx, ev); err != nil {
		h.t.Fatalf("seed condition event: %v", err)
	}
}

func (h *retHarness) pendingCount(boxerID int, et model.EventType) int {
	h.t.Helper()
	evs, err := h.es.GetPendingByBoxerIDAndType(h.ctx, domain.BoxerID(boxerID), et)
	if err != nil {
		h.t.Fatalf("get pending %s: %v", et, err)
	}
	return len(evs)
}

func (h *retHarness) countRows(table, where string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, where), args...).Scan(&n); err != nil {
		h.t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func (h *retHarness) boxerRetired() bool {
	h.t.Helper()
	b, err := h.boxer.GetByID(h.ctx, domain.BoxerID(h.aiID))
	if err != nil {
		h.t.Fatalf("GetByID: %v", err)
	}
	return b.IsRetired()
}

func TestRetirementService_RetiresOnLosingStreak(t *testing.T) {
	h := buildRetirementService(t)
	ctx := h.ctx

	// Four consecutive losses = the low-ambition ceiling.
	for i := 0; i < 4; i++ {
		h.seedLoss(time.Now().Add(time.Duration(i) * time.Hour).Truncate(time.Microsecond))
	}
	// The anchor (ev) is the event being processed — the service preserves it so
	// the processor can complete it. The other pending AI events (a second
	// development + a condition) must be cancelled by retirement.
	ev := h.seedDevelopmentEvent()
	h.seedDevelopmentEvent()
	h.seedConditionEvent()

	retired, err := h.svc.ProcessEvent(ctx, ev)
	if err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if !retired {
		t.Fatalf("retired = false, want true (4 consecutive losses)")
	}
	if !h.boxerRetired() {
		t.Fatalf("boxer.IsRetired() = false, want true")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID); n != 1 {
		t.Fatalf("retirement decision rows = %d, want 1", n)
	}
	if n := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID); n != 1 {
		t.Fatalf("retirement world events = %d, want 1", n)
	}
	if n := h.pendingCount(h.aiID, model.EventTypeDevelopment); n != 1 {
		t.Fatalf("pending development events = %d, want 1 (only the anchor survives; the processor completes it, the second one is cancelled)", n)
	}
	if n := h.pendingCount(h.aiID, model.EventTypeCondition); n != 0 {
		t.Fatalf("pending condition events = %d, want 0 (cancelled)", n)
	}
}

func TestRetirementService_NonAIIsNoop(t *testing.T) {
	h := buildRetirementService(t)
	ctx := h.ctx

	// The opponent boxer has NO persona → non-AI. Give it the same losing
	// streak; retirement must still be a no-op.
	for i := 0; i < 6; i++ {
		fid, err := h.fs.Create(ctx, domain.BoxerID(h.oppID), domain.BoxerID(h.aiID),
			&[]time.Time{time.Now().Add(time.Duration(i) * time.Hour).Truncate(time.Microsecond)}[0], 12)
		if err != nil {
			t.Fatalf("create fight: %v", err)
		}
		w := h.aiID
		if _, err := h.db.ExecContext(ctx,
			"UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW() WHERE id = $2",
			w, int(fid)); err != nil {
			t.Fatalf("mark opponent loss: %v", err)
		}
	}
	ev := &model.ScheduledEvent{
		BoxerID:   h.oppID,
		EventType: model.EventTypeDevelopment,
		EventTime: time.Now().Add(time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(ctx, ev); err != nil {
		t.Fatalf("seed development event: %v", err)
	}

	retired, err := h.svc.ProcessEvent(ctx, ev)
	if err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if retired {
		t.Fatalf("retired = true, want false (non-AI boxer)")
	}
	var bOppRetired bool
	bOpp, err := h.boxer.GetByID(ctx, domain.BoxerID(h.oppID))
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	bOppRetired = bOpp.IsRetired()
	if bOppRetired {
		t.Fatalf("opponent boxer.IsRetired() = true, want false")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement'"); n != 0 {
		t.Fatalf("retirement decision rows = %d, want 0", n)
	}
	if n := h.countRows("world_events", "type = 'retirement'"); n != 0 {
		t.Fatalf("retirement world events = %d, want 0", n)
	}
}

func TestRetirementService_AlreadyRetiredIsIdempotent(t *testing.T) {
	h := buildRetirementService(t)
	ctx := h.ctx

	for i := 0; i < 4; i++ {
		h.seedLoss(time.Now().Add(time.Duration(i) * time.Hour).Truncate(time.Microsecond))
	}
	ev := h.seedDevelopmentEvent()

	// Retire once.
	if retired, err := h.svc.ProcessEvent(ctx, ev); err != nil {
		t.Fatalf("ProcessEvent (first): %v", err)
	} else if !retired {
		t.Fatalf("first ProcessEvent retired = false, want true")
	}
	decisionsAfter := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID)
	eventsAfter := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID)
	if decisionsAfter != 1 || eventsAfter != 1 {
		t.Fatalf("after first: decisions=%d events=%d, want 1/1", decisionsAfter, eventsAfter)
	}

	// Reprocess the same anchor: a fresh pending development event (the first
	// was cancelled), but the boxer is already retired.
	ev2 := h.seedDevelopmentEvent()
	retired, err := h.svc.ProcessEvent(ctx, ev2)
	if err != nil {
		t.Fatalf("ProcessEvent (second): %v", err)
	}
	if !retired {
		t.Fatalf("second ProcessEvent retired = false, want true (idempotent no-op reports retired)")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID); n != decisionsAfter {
		t.Fatalf("retirement decision rows = %d, want unchanged %d", n, decisionsAfter)
	}
	if n := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID); n != eventsAfter {
		t.Fatalf("retirement world events = %d, want unchanged %d", n, eventsAfter)
	}
}

func TestRetirementService_NoRetirementWhenHealthyYoung(t *testing.T) {
	h := buildRetirementService(t)
	ctx := h.ctx

	// Healthy, young, low-ambition, no goal, and NOT on a losing streak
	// (two losses only — below the 4-loss ceiling). Must not retire.
	for i := 0; i < 2; i++ {
		h.seedLoss(time.Now().Add(time.Duration(i) * time.Hour).Truncate(time.Microsecond))
	}
	ev := h.seedDevelopmentEvent()

	retired, err := h.svc.ProcessEvent(ctx, ev)
	if err != nil {
		t.Fatalf("ProcessEvent: %v", err)
	}
	if retired {
		t.Fatalf("retired = true, want false (healthy, young, streak below ceiling)")
	}
	if h.boxerRetired() {
		t.Fatalf("boxer.IsRetired() = true, want false")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement'"); n != 0 {
		t.Fatalf("retirement decision rows = %d, want 0", n)
	}
	if n := h.countRows("world_events", "type = 'retirement'"); n != 0 {
		t.Fatalf("retirement world events = %d, want 0", n)
	}
	// A healthy young boxer keeps its pending development work.
	if n := h.pendingCount(h.aiID, model.EventTypeDevelopment); n != 1 {
		t.Fatalf("pending development events = %d, want 1 (kept for an active boxer)", n)
	}
}
