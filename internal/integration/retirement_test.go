//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// retE2EHarness drives the MAT-187 retirement path end-to-end over an isolated
// test DB: one AI boxer (persona) and one opponent boxer (no persona), wired
// through the EventProcessor's development-event → retirement seam.
type retE2EHarness struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	es    *store.ScheduledEventStore
	boxer *store.BoxerStore
	fs    *store.FightStore
	ps    *store.PersonaStore
	gs    *store.GoalStore
	lg    logger.Logger
	aiID  int
	oppID int
}

func newRetE2EHarness(t *testing.T) *retE2EHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "retirement_e2e", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	h := &retE2EHarness{
		t:     t,
		ctx:   context.Background(),
		db:    testDB,
		es:    store.NewScheduledEventStore(testDB),
		boxer: store.NewBoxerStore(testDB),
		fs:    store.NewFightStore(testDB),
		ps:    store.NewPersonaStore(testDB),
		gs:    store.NewGoalStore(testDB),
		lg:    *logger.New("retirement_e2e_test"),
	}
	h.oppID = h.newBoxer("E2EOpp")
	h.aiID = h.newBoxer("E2EAI")

	// AI boxer: low-ambition persona → 4-loss retirement ceiling
	// (ambitionBonus(20)=0), healthy (no burnout), young (no age rule), no goal
	// (no goal rule). Only the losing-streak rule can fire.
	if err := h.ps.Upsert(h.ctx, &model.Persona{
		BoxerID:    h.aiID,
		Archetype:  "disciplined",
		Aggression: 50,
		Discipline: 70,
		Ambition:   20,
		Caution:    60,
		Potential:  70,
	}); err != nil {
		t.Fatalf("upsert persona: %v", err)
	}
	return h
}

func (h *retE2EHarness) newBoxer(name string) int {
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

// newProcessor wires the EventProcessor that drives the development-event →
// retirement seam. Both the retirement and development services are injected
// so a non-AI boxer's development event still completes (non-AI dev is a
// no-op) rather than failing on a nil development service.
func (h *retE2EHarness) newProcessor() *service.EventProcessor {
	h.t.Helper()
	retSvc := service.NewRetirementService(
		h.db,
		h.boxer,
		h.ps,
		h.fs,
		h.gs,
		store.NewRankingsStore(h.db),
		h.es,
		world.ImportanceRules{UpsetMinRankGap: 3, RankMovementTopN: 10, WorldTopN: 3},
		h.lg,
	)
	retSvc.SetWorldEvents(store.NewWorldEventStore(h.db))

	proc := service.NewEventProcessor(h.es, h.boxer, nil, nil, nil, h.lg)
	proc.SetRetirementService(retSvc)
	proc.SetDevelopmentService(service.NewDevelopmentService(
		h.db,
		h.boxer,
		store.NewTrainingSessionStore(h.db),
		h.ps,
		h.es,
		time.Hour,
		5.0,
		h.lg,
	))
	return proc
}

// seedLossFor records a completed fight in which loserID lost to winnerID
// (a win/draw would end a losing streak).
func (h *retE2EHarness) seedLossFor(loserID, winnerID int, at time.Time) {
	h.t.Helper()
	st := at.Truncate(time.Microsecond)
	fid, err := h.fs.Create(h.ctx, domain.BoxerID(loserID), domain.BoxerID(winnerID), &st, 12)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		"UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW() WHERE id = $2",
		winnerID, int(fid)); err != nil {
		h.t.Fatalf("mark loss: %v", err)
	}
}

func (h *retE2EHarness) seedLoss(at time.Time) {
	h.seedLossFor(h.aiID, h.oppID, at)
}

// seedScheduledFight creates a FUTURE, non-completed fight (the "final bout"
// that retirement must keep) and returns its id.
func (h *retE2EHarness) seedScheduledFight() int {
	h.t.Helper()
	st := time.Now().Add(48 * time.Hour).Truncate(time.Microsecond)
	fid, err := h.fs.Create(h.ctx, domain.BoxerID(h.aiID), domain.BoxerID(h.oppID), &st, 12)
	if err != nil {
		h.t.Fatalf("create scheduled fight: %v", err)
	}
	return int(fid)
}

func (h *retE2EHarness) seedDevelopmentEventFor(boxerID int) *model.ScheduledEvent {
	h.t.Helper()
	ev := &model.ScheduledEvent{
		BoxerID:   boxerID,
		EventType: model.EventTypeDevelopment,
		EventTime: time.Now().Add(time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(h.ctx, ev); err != nil {
		h.t.Fatalf("seed development event: %v", err)
	}
	return ev
}

func (h *retE2EHarness) seedConditionEventFor(boxerID int) {
	h.t.Helper()
	ev := &model.ScheduledEvent{
		BoxerID:   boxerID,
		EventType: model.EventTypeCondition,
		EventTime: time.Now().Add(2 * time.Hour).Truncate(time.Microsecond),
		Processed: false,
	}
	if err := h.es.Create(h.ctx, ev); err != nil {
		h.t.Fatalf("seed condition event: %v", err)
	}
}

func (h *retE2EHarness) countRows(table, where string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, where), args...).Scan(&n); err != nil {
		h.t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func (h *retE2EHarness) boxerRetired(id int) bool {
	h.t.Helper()
	b, err := h.boxer.GetByID(h.ctx, domain.BoxerID(id))
	if err != nil {
		h.t.Fatalf("GetByID: %v", err)
	}
	return b.IsRetired()
}

func (h *retE2EHarness) pendingCount(boxerID int, et model.EventType) int {
	h.t.Helper()
	evs, err := h.es.GetPendingByBoxerIDAndType(h.ctx, domain.BoxerID(boxerID), et)
	if err != nil {
		h.t.Fatalf("get pending %s: %v", et, err)
	}
	return len(evs)
}

// isOpponentCandidate reports whether the AI boxer is a candidate for the
// opponent boxer (the MAT-187 exclusion check).
func (h *retE2EHarness) isOpponentCandidate(id int) bool {
	h.t.Helper()
	ops, err := db.FindOpponents(h.db, h.oppID, db.OpponentFilter{
		BoxerID:       h.oppID,
		MinLevel:      1,
		MaxLevel:      10,
		ExcludeOwned:  false,
		HealthyOnly:   false,
		AvailableOnly: false,
		IncludeAI:     true,
		MaxResults:    50,
	})
	if err != nil {
		// FindOpponents signals an empty result with an error; that means the
		// AI boxer is not a candidate (exactly the post-retirement case).
		if errors.Is(err, db.ErrNoOpponentsFound) {
			return false
		}
		h.t.Fatalf("FindOpponents: %v", err)
	}
	for _, o := range ops {
		if o.Boxer.ID == id {
			return true
		}
	}
	return false
}

func (h *retE2EHarness) totalBoxerCount() int {
	h.t.Helper()
	n, err := store.NewRankingsStore(h.db).GetTotalBoxerCount(h.ctx)
	if err != nil {
		h.t.Fatalf("GetTotalBoxerCount: %v", err)
	}
	return n
}

// TestRetirement_LosingStreak_E2E drives a 4-loss AI boxer through the
// EventProcessor's development-event hook and asserts the full consequence
// chain: retired flag, one decision row, one world event, the already-scheduled
// final bout is KEPT, pending AI events are cancelled, and the boxer drops out
// of opponent discovery + rankings.
func TestRetirement_LosingStreak_E2E(t *testing.T) {
	h := newRetE2EHarness(t)
	ctx := h.ctx

	// Non-vacuity: while active, the AI boxer is a candidate for the opponent.
	if !h.isOpponentCandidate(h.aiID) {
		t.Fatalf("AI boxer not an opponent candidate while active")
	}

	for i := 0; i < 4; i++ {
		h.seedLoss(time.Now().Add(time.Duration(i) * time.Hour))
	}
	finalFight := h.seedScheduledFight()
	ev := h.seedDevelopmentEventFor(h.aiID)
	h.seedConditionEventFor(h.aiID)

	if err := h.newProcessor().ProcessScheduledEvent(ctx, ev); err != nil {
		t.Fatalf("ProcessScheduledEvent: %v", err)
	}

	if !h.boxerRetired(h.aiID) {
		t.Fatalf("AI boxer.IsRetired() = false, want true")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID); n != 1 {
		t.Fatalf("retirement decision rows = %d, want 1", n)
	}
	if n := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID); n != 1 {
		t.Fatalf("retirement world events = %d, want 1", n)
	}
	// The scheduled final bout is kept (retirement never deletes fights).
	if n := h.countRows("fights", "id = $1", finalFight); n != 1 {
		t.Fatalf("final bout rows = %d, want 1 (kept as the final bout)", n)
	}
	// Pending AI-scheduling events are cancelled (the anchor itself is completed by the processor).
	if n := h.pendingCount(h.aiID, model.EventTypeCondition); n != 0 {
		t.Fatalf("pending condition events = %d, want 0 (cancelled)", n)
	}
	// Excluded from opponent discovery + rankings.
	if h.isOpponentCandidate(h.aiID) {
		t.Fatalf("retired AI boxer is still an opponent candidate")
	}
	if n := h.totalBoxerCount(); n != 1 {
		t.Fatalf("total boxer count = %d, want 1 (retired AI excluded from rankings)", n)
	}
}

// TestRetirement_ReprocessIdempotent verifies that reprocessing an already
// completed anchor event is a clean no-op at the processor level (no duplicate
// decision row, no duplicate world event, still retired).
func TestRetirement_ReprocessIdempotent(t *testing.T) {
	h := newRetE2EHarness(t)
	ctx := h.ctx

	for i := 0; i < 4; i++ {
		h.seedLoss(time.Now().Add(time.Duration(i) * time.Hour))
	}
	ev := h.seedDevelopmentEventFor(h.aiID)

	if err := h.newProcessor().ProcessScheduledEvent(ctx, ev); err != nil {
		t.Fatalf("first ProcessScheduledEvent: %v", err)
	}
	if !h.boxerRetired(h.aiID) {
		t.Fatalf("AI boxer not retired after first pass")
	}
	decisionsAfter := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID)
	eventsAfter := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID)
	if decisionsAfter != 1 || eventsAfter != 1 {
		t.Fatalf("after first pass: decisions=%d events=%d, want 1/1", decisionsAfter, eventsAfter)
	}

	// A fresh processor reprocessing the SAME (now completed) anchor event.
	if err := h.newProcessor().ProcessScheduledEvent(ctx, ev); err != nil {
		t.Fatalf("reprocess ProcessScheduledEvent: %v", err)
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1", h.aiID); n != decisionsAfter {
		t.Fatalf("decision rows = %d, want unchanged %d", n, decisionsAfter)
	}
	if n := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID); n != eventsAfter {
		t.Fatalf("world events = %d, want unchanged %d", n, eventsAfter)
	}
	if !h.boxerRetired(h.aiID) {
		t.Fatalf("AI boxer.IsRetired() = false after reprocess, want true")
	}
}

// TestRetirement_NonAIBoxer_Noop verifies a non-AI boxer (no persona) with the
// same losing streak is left untouched by the retirement path.
func TestRetirement_NonAIBoxer_Noop(t *testing.T) {
	h := newRetE2EHarness(t)
	ctx := h.ctx

	// The opponent (non-AI) has a losing streak too; retirement must not touch it.
	for i := 0; i < 4; i++ {
		h.seedLossFor(h.oppID, h.aiID, time.Now().Add(time.Duration(i)*time.Hour))
	}
	ev := h.seedDevelopmentEventFor(h.oppID)

	if err := h.newProcessor().ProcessScheduledEvent(ctx, ev); err != nil {
		t.Fatalf("ProcessScheduledEvent: %v", err)
	}

	if h.boxerRetired(h.oppID) {
		t.Fatalf("non-AI boxer.IsRetired() = true, want false")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement'"); n != 0 {
		t.Fatalf("retirement decision rows = %d, want 0", n)
	}
	if n := h.countRows("world_events", "type = 'retirement'"); n != 0 {
		t.Fatalf("retirement world events = %d, want 0", n)
	}
}

// TestRetirement_AchievedGoalRetires verifies the dormant goal rule: an
// achieved 'retirement'-type goal retires the boxer regardless of other
// conditions, and the decision row records the 'goal' rule.
func TestRetirement_AchievedGoalRetires(t *testing.T) {
	h := newRetE2EHarness(t)
	ctx := h.ctx

	// Young, healthy, no losing streak — only the achieved goal can fire.
	gid, err := h.gs.Insert(ctx, h.aiID, model.Goal{Type: "retirement"}, time.Now())
	if err != nil {
		t.Fatalf("insert goal: %v", err)
	}
	if _, err := h.db.ExecContext(ctx,
		"UPDATE goals SET status = 'achieved', resolved_at = NOW() WHERE id = $1", gid); err != nil {
		t.Fatalf("achieve goal: %v", err)
	}

	ev := h.seedDevelopmentEventFor(h.aiID)
	if err := h.newProcessor().ProcessScheduledEvent(ctx, ev); err != nil {
		t.Fatalf("ProcessScheduledEvent: %v", err)
	}

	if !h.boxerRetired(h.aiID) {
		t.Fatalf("AI boxer.IsRetired() = false, want true (achieved retirement goal)")
	}
	if n := h.countRows("ai_decisions", "subsystem = 'retirement' AND boxer_id = $1 AND inputs->>'rule' = 'goal'", h.aiID); n != 1 {
		t.Fatalf("goal-rule decision rows = %d, want 1", n)
	}
	if n := h.countRows("world_events", "type = 'retirement' AND actor_boxer_id = $1", h.aiID); n != 1 {
		t.Fatalf("retirement world events = %d, want 1", n)
	}
}
