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

// MAT-205: the rivalry pipeline on an isolated DB. Tests drive RivalryService
// directly (the worker wiring mirrors the milestone service's); each uses a
// hand-seeded completed fight so outcome, method and stored health/rank
// snapshots are exactly what the test wants to exercise.

type rivalryHarness struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	boxers   *store.BoxerStore
	personas *store.PersonaStore
	fights   *store.FightStore
	rivals   *store.RivalryStore
	wes      *store.WorldEventStore
	svc      *service.RivalryService
	lg       logger.Logger
}

func newRivalryHarness(t *testing.T) *rivalryHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "rivalries_e2e", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	h := &rivalryHarness{
		t:        t,
		ctx:      context.Background(),
		db:       testDB,
		boxers:   store.NewBoxerStore(testDB),
		personas: store.NewPersonaStore(testDB),
		fights:   store.NewFightStore(testDB),
		rivals:   store.NewRivalryStore(testDB),
		wes:      store.NewWorldEventStore(testDB),
		lg:       *logger.New("rivalries_e2e_test"),
	}
	h.svc = service.NewRivalryService(
		testDB, h.boxers, h.personas, h.fights, h.rivals, h.lg)
	h.svc.SetWorldEvents(h.wes)
	return h
}

// newAIBoxer creates an AI boxer (persona seeded unless skipPersona).
func (h *rivalryHarness) newAIBoxer(name string, withPersona bool) domain.BoxerID {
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
		Strength: 60, Defense: 60, Agility: 80,
		Level: 5, Age: 25,
	}
	if err := h.boxers.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer %s: %v", name, err)
	}
	id := domain.BoxerID(b.ID)
	if withPersona {
		if err := h.personas.Upsert(h.ctx, &model.Persona{
			BoxerID: int(id), Archetype: "grinder",
			Aggression: 50, Discipline: 50, Ambition: 50, Caution: 50, Potential: 60,
		}); err != nil {
			h.t.Fatalf("upsert persona: %v", err)
		}
	}
	return id
}

// seedCloseDecisionFight records a completed non-KO decision where both
// boxers finished above the close-decision health proxy (> 25).
func (h *rivalryHarness) seedCloseDecisionFight(a, b domain.BoxerID, winnerID domain.BoxerID, at time.Time) int {
	h.t.Helper()
	st := at.Truncate(time.Microsecond)
	fid, err := h.fights.Create(h.ctx, a, b, &st, 3)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW(), updated_at = now(),
		 data = jsonb_build_object('method', 'decision', 'is_knockout', false,
		 	'boxer1_health', 60, 'boxer2_health', 55,
		 	'boxer1_pre_rank', 0, 'boxer2_pre_rank', 0)
		 WHERE id = $2`,
		int(winnerID), int(fid)); err != nil {
		h.t.Fatalf("mark completed: %v", err)
	}
	return int(fid)
}

func (h *rivalryHarness) seedDrawFight(a, b domain.BoxerID, at time.Time) int {
	h.t.Helper()
	st := at.Truncate(time.Microsecond)
	fid, err := h.fights.Create(h.ctx, a, b, &st, 3)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE fights SET status = 'completed', winner_id = NULL, end_time = NOW(), updated_at = now()
		 WHERE id = $1`, int(fid)); err != nil {
		h.t.Fatalf("mark draw: %v", err)
	}
	return int(fid)
}

func (h *rivalryHarness) rivalryCount() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx, `SELECT COUNT(*) FROM boxer_rivalries`).Scan(&n); err != nil {
		h.t.Fatalf("count rivalries: %v", err)
	}
	return n
}

func (h *rivalryHarness) decisionRows(boxerID int) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM ai_decisions WHERE subsystem = 'rivalries' AND boxer_id = $1`,
		boxerID).Scan(&n); err != nil {
		h.t.Fatalf("count decisions: %v", err)
	}
	return n
}

func (h *rivalryHarness) worldEventCount(typ string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM world_events WHERE type = $1`, typ).Scan(&n); err != nil {
		h.t.Fatalf("count world events: %v", err)
	}
	return n
}

// TestRivalry_CloseDecisionFormsE2E: a close-decision fight between two AI
// boxers forms an intensity-2 rivalry with a decision row and a world event;
// reprocessing the same fight is a no-op (decision anchor guard).
func TestRivalry_CloseDecisionFormsE2E(t *testing.T) {
	h := newRivalryHarness(t)
	a := h.newAIBoxer("rival-a", true)
	b := h.newAIBoxer("rival-b", true)

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	fightID := h.seedCloseDecisionFight(a, b, a, now)

	if err := h.svc.OnFightCompleted(h.ctx, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	if h.rivalryCount() != 1 {
		t.Fatalf("want 1 rivalry row, got %d", h.rivalryCount())
	}
	r, err := h.rivals.GetPair(h.ctx, int(a), int(b))
	if err != nil {
		t.Fatalf("GetPair: %v", err)
	}
	if r.Intensity != 2 || r.State != "active" {
		t.Fatalf("want active intensity-2 rivalry, got %+v", r)
	}
	// Decision rows recorded for BOTH participants (pair-level anchor per boxer).
	if h.decisionRows(int(a)) != 1 || h.decisionRows(int(b)) != 1 {
		t.Fatalf("want 1 decision row per boxer, got a=%d b=%d", h.decisionRows(int(a)), h.decisionRows(int(b)))
	}
	if h.worldEventCount("rivalry_formed") != 1 {
		t.Fatalf("want 1 rivalry_formed event, got %d", h.worldEventCount("rivalry_formed"))
	}

	// Reprocess: anchor guard makes it a no-op.
	if err := h.svc.OnFightCompleted(h.ctx, fightID, now); err != nil {
		t.Fatalf("reprocess OnFightCompleted: %v", err)
	}
	if h.rivalryCount() != 1 || h.decisionRows(int(a)) != 1 {
		t.Fatalf("reprocess created duplicates: rivalries=%d decisions=%d", h.rivalryCount(), h.decisionRows(int(a)))
	}
}

// TestRivalry_PlayerBoxerNeverForms: a fight between an AI boxer and a player
// boxer (no persona) creates no rivalry row.
func TestRivalry_PlayerBoxerNeverForms(t *testing.T) {
	h := newRivalryHarness(t)
	ai := h.newAIBoxer("ai-side", true)
	player := h.newAIBoxer("player-side", false)

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	fightID := h.seedCloseDecisionFight(ai, player, ai, now)

	if err := h.svc.OnFightCompleted(h.ctx, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}
	if h.rivalryCount() != 0 {
		t.Fatalf("player boxer fight must not form a rivalry, got %d rows", h.rivalryCount())
	}
}

// TestRivalry_DrawRecordsAnchorOnly: a draw produces the decision anchor but
// no rivalry row (draws are no-ops for formation).
func TestRivalry_DrawRecordsAnchorOnly(t *testing.T) {
	h := newRivalryHarness(t)
	a := h.newAIBoxer("draw-a", true)
	b := h.newAIBoxer("draw-b", true)

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	fightID := h.seedDrawFight(a, b, now)

	if err := h.svc.OnFightCompleted(h.ctx, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}
	if h.rivalryCount() != 0 {
		t.Fatalf("draw must not form a rivalry, got %d rows", h.rivalryCount())
	}
	if h.decisionRows(int(a)) != 1 || h.decisionRows(int(b)) != 1 {
		t.Fatalf("draw should still record anchors: a=%d b=%d", h.decisionRows(int(a)), h.decisionRows(int(b)))
	}
}

// TestRivalry_RetiredBoxerSkipped: a retired AI boxer in an otherwise
// qualifying fight forms no rivalry.
func TestRivalry_RetiredBoxerSkipped(t *testing.T) {
	h := newRivalryHarness(t)
	a := h.newAIBoxer("retired-a", true)
	b := h.newAIBoxer("active-b", true)
	retiredAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET retired_at = $1 WHERE id = $2`, retiredAt, int(a)); err != nil {
		t.Fatalf("retire boxer: %v", err)
	}

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	fightID := h.seedCloseDecisionFight(a, b, b, now)

	if err := h.svc.OnFightCompleted(h.ctx, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}
	if h.rivalryCount() != 0 {
		t.Fatalf("retired boxer must not form a rivalry, got %d rows", h.rivalryCount())
	}
}

var _ = domain.BoxerID(0) // keep domain import if helpers change