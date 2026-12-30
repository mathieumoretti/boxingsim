//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
)

// MAT-198: the post-fight setback pipeline on an isolated DB. Tests drive
// SetbackService directly (the worker wiring is pinned by E2E runs); each uses
// a hand-seeded completed fight so the outcome and the stored pre-ranks are
// exactly what the test wants to exercise.

type setbackHarness struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	boxers   *store.BoxerStore
	personas *store.PersonaStore
	fights   *store.FightStore
	rankings *store.RankingsStore
	goals    *store.GoalStore
	setbacks *store.SetbackStore
	wes      *store.WorldEventStore
	svc      *service.SetbackService
	lg       logger.Logger
}

func newSetbackHarness(t *testing.T) *setbackHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "setbacks_e2e", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	h := &setbackHarness{
		t:        t,
		ctx:      context.Background(),
		db:       testDB,
		boxers:   store.NewBoxerStore(testDB),
		personas: store.NewPersonaStore(testDB),
		fights:   store.NewFightStore(testDB),
		rankings: store.NewRankingsStore(testDB),
		goals:    store.NewGoalStore(testDB),
		setbacks: store.NewSetbackStore(testDB),
		wes:      store.NewWorldEventStore(testDB),
		lg:       *logger.New("setbacks_e2e_test"),
	}
	h.svc = service.NewSetbackService(
		testDB, h.boxers, h.personas, h.fights, h.rankings, h.goals, h.setbacks, h.lg)
	h.svc.SetWorldEvents(h.wes)
	return h
}

// newAIBoxer creates a boxer owned by a fresh user with the given career state.
// Level defaults to 5 (as do the seeded boxers', so it cancels out of the
// power score).
func (h *setbackHarness) newAIBoxer(name string, age, wins, losses int, strength float64) domain.BoxerID {
	h.t.Helper()
	return h.newBoxerAtLevel(name, age, wins, losses, 5, strength)
}

// newBoxerAtLevel creates a boxer with an explicit level, so a test can place
// it deterministically in the power-score ranking.
func (h *setbackHarness) newBoxerAtLevel(name string, age, wins, losses, level int, strength float64) domain.BoxerID {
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
		Strength: strength, Defense: 60, Agility: 80,
		Level: level, Age: age,
		Wins: wins, Losses: losses,
	}
	if err := h.boxers.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer %s: %v", name, err)
	}
	return domain.BoxerID(b.ID)
}

// powerScore mirrors the store's power-score ORDER BY expression so a test can
// reason about where a seeded boxer lands without querying rankings.
func powerScore(wins, knockouts, level int) int { return wins*2 + knockouts + level*3 }

func (h *setbackHarness) seedPersona(boxerID domain.BoxerID, discipline, ambition, caution, potential float64) {
	h.t.Helper()
	if err := h.personas.Upsert(h.ctx, &model.Persona{
		BoxerID: int(boxerID), Archetype: "grinder",
		Aggression: 50, Discipline: discipline, Ambition: ambition, Caution: caution, Potential: potential,
	}); err != nil {
		h.t.Fatalf("upsert persona: %v", err)
	}
}

// seedLoss records a completed fight in which loser lost to winner, with the
// pre-rank snapshot written into fights.data exactly as the live simulator does.
// The boxer increment mirrors what the fight-completion transaction does: the
// loser's career loss counter goes up (boxer1 is always the subject here).
func (h *setbackHarness) seedLoss(loserID, winnerID domain.BoxerID, at time.Time, boxer1PreRank, boxer2PreRank int) int {
	h.t.Helper()
	st := at.Truncate(time.Microsecond)
	fid, err := h.fights.Create(h.ctx, loserID, winnerID, &st, 3)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW(), updated_at = now(),
		 data = jsonb_build_object('boxer1_pre_rank', $2::int, 'boxer2_pre_rank', $3::int)
		 WHERE id = $4`,
		int(winnerID), boxer1PreRank, boxer2PreRank, int(fid)); err != nil {
		h.t.Fatalf("mark loss: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET losses = losses + 1 WHERE id = $1`, int(loserID)); err != nil {
		h.t.Fatalf("increment loser losses: %v", err)
	}
	return int(fid)
}

func (h *setbackHarness) countSetbacks(boxerID domain.BoxerID) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM boxer_setbacks WHERE boxer_id = $1`, int(boxerID)).Scan(&n); err != nil {
		h.t.Fatalf("count setbacks: %v", err)
	}
	return n
}

func (h *setbackHarness) decisionInputs(t *testing.T, boxerID domain.BoxerID) map[string]any {
	t.Helper()
	var inputsJSON []byte
	err := h.db.QueryRowContext(h.ctx,
		`SELECT inputs FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'setbacks' ORDER BY id DESC LIMIT 1`,
		int(boxerID)).Scan(&inputsJSON)
	if err != nil {
		t.Fatalf("read setbacks decision for %d: %v", int(boxerID), err)
	}
	var m map[string]any
	if err := json.Unmarshal(inputsJSON, &m); err != nil {
		t.Fatalf("unmarshal decision inputs: %v", err)
	}
	return m
}

func (h *setbackHarness) countDecisions(boxerID domain.BoxerID) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'setbacks'`, int(boxerID)).Scan(&n); err != nil {
		h.t.Fatalf("count decisions: %v", err)
	}
	return n
}

func (h *setbackHarness) activeRankGoals(boxerID domain.BoxerID) []model.Goal {
	h.t.Helper()
	gs, err := h.goals.GetActive(h.ctx, int(boxerID))
	if err != nil {
		h.t.Fatalf("active goals: %v", err)
	}
	return gs
}

// setbackFixedNow is the deterministic game time for the pipeline calls.
var setbackFixedNow = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func TestSetback_FirstLossReaction(t *testing.T) {
	h := newSetbackHarness(t)
	// Boxer with 0 prior losses and low discipline (30 < 40): loses for the
	// first time → first_loss setback + training_nudge branch, no revision.
	aiBoxer := h.newAIBoxer("SB AI First", 25, 3, 0, 70)
	h.seedPersona(aiBoxer, 30, 50, 40, 60)
	opp := h.newAIBoxer("SB Opp", 26, 10, 2, 80)
	now := setbackFixedNow
	// Subject is boxer1 (the loser). Winner ranks 2 vs subject's 3 = a 1-place
	// gap under the upset threshold → not an upset, so the loss classifies as
	// first_loss. (Upset would need winner_pre_rank - loser_pre_rank >= 3.)
	fightID := h.seedLoss(aiBoxer, opp, now.Add(-time.Hour), 3, 2)

	if err := h.svc.OnFightCompleted(h.ctx, aiBoxer, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	if n := h.countSetbacks(aiBoxer); n != 1 {
		t.Fatalf("setback rows = %d, want 1", n)
	}
	var stype string
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT setback_type FROM boxer_setbacks WHERE boxer_id = $1`, int(aiBoxer)).Scan(&stype); err != nil {
		t.Fatalf("read setback type: %v", err)
	}
	if stype != "first_loss" {
		t.Fatalf("setback type = %q, want first_loss", stype)
	}

	inputs := h.decisionInputs(t, aiBoxer)
	if inputs["fight_id"] == nil {
		t.Fatal("decision inputs missing fight_id")
	}
	if inputs["setback_type"] != "first_loss" {
		t.Fatalf("inputs.setback_type = %v, want first_loss", inputs["setback_type"])
	}
	branches, _ := inputs["reactions_applied"].([]any)
	foundNudge := false
	for _, b := range branches {
		if s, _ := b.(string); s == "training_nudge" {
			foundNudge = true
		}
	}
	if !foundNudge {
		t.Fatalf("reactions_applied = %v, want training_nudge", inputs["reactions_applied"])
	}

	// The first-loss branch revises nothing: no rank_target goal is created.
	for _, g := range h.activeRankGoals(aiBoxer) {
		if g.Type == "rank_target" {
			t.Fatalf("unexpected active rank_target after non-revision branch: %+v", g)
		}
	}
}

func TestSetback_ReprocessNoOp(t *testing.T) {
	h := newSetbackHarness(t)
	aiBoxer := h.newAIBoxer("SB AI Reproc", 25, 0, 0, 70)
	h.seedPersona(aiBoxer, 30, 50, 40, 60)
	opp := h.newAIBoxer("SB Reproc Opp", 26, 10, 2, 80)
	now := setbackFixedNow
	fightID := h.seedLoss(aiBoxer, opp, now.Add(-time.Hour), 2, 5)

	if err := h.svc.OnFightCompleted(h.ctx, aiBoxer, fightID, now); err != nil {
		t.Fatalf("first OnFightCompleted: %v", err)
	}
	// Reprocessing the same fight must be an exact no-op.
	if err := h.svc.OnFightCompleted(h.ctx, aiBoxer, fightID, now); err != nil {
		t.Fatalf("second OnFightCompleted: %v", err)
	}

	if n := h.countSetbacks(aiBoxer); n != 1 {
		t.Fatalf("setback rows after reprocess = %d, want 1", n)
	}
	if n := h.countDecisions(aiBoxer); n != 1 {
		t.Fatalf("decision rows after reprocess = %d, want 1", n)
	}
	var goalCount int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM goals WHERE boxer_id = $1`, int(aiBoxer)).Scan(&goalCount); err != nil {
		t.Fatalf("count goals: %v", err)
	}
	if goalCount != 0 {
		t.Fatalf("goals after reprocess = %d, want 0", goalCount)
	}
}

func TestSetback_DrawNoSetback(t *testing.T) {
	h := newSetbackHarness(t)
	aiBoxer := h.newAIBoxer("SB AI Draw", 25, 4, 1, 70)
	h.seedPersona(aiBoxer, 30, 50, 40, 60)
	opp := h.newAIBoxer("SB Draw Opp", 26, 8, 3, 80)
	now := setbackFixedNow

	// A completed draw: WinnerID nil for both boxers.
	st := now.Add(-time.Hour).Truncate(time.Microsecond)
	fid, err := h.fights.Create(h.ctx, aiBoxer, opp, &st, 3)
	if err != nil {
		t.Fatalf("create fight: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE fights SET status = 'completed', end_time = NOW() WHERE id = $1`, int(fid)); err != nil {
		t.Fatalf("mark draw: %v", err)
	}

	if err := h.svc.OnFightCompleted(h.ctx, aiBoxer, int(fid), now); err != nil {
		t.Fatalf("OnFightCompleted ai: %v", err)
	}
	// The opponent has no persona (non-AI): the service must skip it cleanly.
	if err := h.svc.OnFightCompleted(h.ctx, opp, int(fid), now); err != nil {
		t.Fatalf("OnFightCompleted opp (non-AI): %v", err)
	}

	for _, id := range []domain.BoxerID{aiBoxer, opp} {
		if n := h.countSetbacks(id); n != 0 {
			t.Fatalf("boxer %d setback rows = %d, want 0 for a draw", int(id), n)
		}
		if n := h.countDecisions(id); n != 0 {
			t.Fatalf("boxer %d setbacks decisions = %d, want 0 for a draw", int(id), n)
		}
	}
}

func TestSetback_ComebackBounds(t *testing.T) {
	h := newSetbackHarness(t)
	now := setbackFixedNow

	// In-bounds boxer: potential 70, age 30, peak_rank 15 (stored), current rank
	// 42 = 40 level-8 fillers ahead + a low filler behind. One resolved
	// rank_target below the current rank satisfies the prior-ambition bound;
	// drop from peak = 42 - 15 = 27 >= 10, so the gate passes.
	// Power score is wins*2 + knockouts + level*3 (strength does not enter it),
	// so ranks are placed by explicit levels: fillers at level 8 score >= 84 vs
	// the subject's level-5/20-win profile = 55.
	const inBounds = "SB AI Comeback"
	inBoxer := h.newAIBoxer(inBounds, 30, 20, 12, 75) // score 20*2 + 0 + 5*3 = 55
	h.seedPersona(inBoxer, 60, 80, 40, 70)
	if _, err := h.db.ExecContext(h.ctx, `UPDATE personas SET peak_rank = 15 WHERE boxer_id = $1`, int(inBoxer)); err != nil {
		t.Fatalf("set peak: %v", err)
	}
	for i := 0; i < 40; i++ {
		// Level 8 -> score (30+i)*2 + 0 + 24 >= 84 > subject's 55, so all rank ahead.
		h.newBoxerAtLevel(fmt.Sprintf("SB Strong %02d", i), 25, 30+i, 1, 8, 78)
	}
	h.newAIBoxer("SB Tail Filler", 24, 0, 1, 40) // score 0 + 0 + 15 = 15 < 55 -> behind the subject
	if _, err := h.goals.Insert(h.ctx, int(inBoxer), model.Goal{
		Type: "rank_target", Params: map[string]any{"criterion": "overall", "rank": 50}, Priority: 0.8,
	}, now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("insert prior goal: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE goals SET status = 'achieved', resolved_at = $2 WHERE boxer_id = $1 AND type = 'rank_target'`,
		int(inBoxer), now.Add(-time.Hour)); err != nil {
		t.Fatalf("resolve prior goal: %v", err)
	}
	opp := h.newAIBoxer("SB Comeback Opp", 27, 5, 5, 60) // score 25 < 55 -> behind the subject
	fightID := h.seedLoss(inBoxer, opp, now.Add(-time.Hour), 41, 42)

	if err := h.svc.OnFightCompleted(h.ctx, inBoxer, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	var goalType string
	var goalRank int
	err := h.db.QueryRowContext(h.ctx, `
		SELECT type, (params->>'rank')::int FROM goals WHERE boxer_id = $1 AND status = 'active'`, int(inBoxer)).Scan(&goalType, &goalRank)
	if err != nil {
		t.Fatalf("read comeback goal: %v", err)
	}
	if goalType != "rank_target" || goalRank != 7 { // max(1, floor(15/2)) = 7
		t.Fatalf("comeback goal = (%q, %d), want (rank_target, 7)", goalType, goalRank)
	}
	var evCount int
	if err := h.db.QueryRowContext(h.ctx, `
		SELECT COUNT(*) FROM world_events WHERE actor_boxer_id = $1 AND type = 'goal_setback_comeback'`, int(inBoxer)).Scan(&evCount); err != nil {
		t.Fatalf("count comeback events: %v", err)
	}
	if evCount != 1 {
		t.Fatalf("comeback world events = %d, want 1", evCount)
	}
	inputs := h.decisionInputs(t, inBoxer)
	cb, ok := inputs["comeback"].(map[string]any)
	if !ok || cb["fired"] != true {
		t.Fatalf("decision inputs.comeback = %v, want fired:true", inputs["comeback"])
	}

	// Out-of-bounds twin: potential 60 (< 65) → no comeback goal or event.
	outBoxer := h.newAIBoxer("SB AI NoComeback", 30, 20, 12, 75)
	h.seedPersona(outBoxer, 60, 80, 40, 60)
	if _, err := h.db.ExecContext(h.ctx, `UPDATE personas SET peak_rank = 15 WHERE boxer_id = $1`, int(outBoxer)); err != nil {
		t.Fatalf("set peak: %v", err)
	}
	// Same sub-gap delta as the in-bounds fight (winner 42 vs subject 41): this
	// twin must differ ONLY by potential (60 < 65), so no upset classification
	// can leak into its goal set.
	fightID2 := h.seedLoss(outBoxer, opp, now.Add(-time.Hour), 41, 42)
	if err := h.svc.OnFightCompleted(h.ctx, outBoxer, fightID2, now); err != nil {
		t.Fatalf("OnFightCompleted out: %v", err)
	}
	var goalsOut int
	if err := h.db.QueryRowContext(h.ctx, `
		SELECT COUNT(*) FROM goals WHERE boxer_id = $1`, int(outBoxer)).Scan(&goalsOut); err != nil {
		t.Fatalf("count out goals: %v", err)
	}
	if goalsOut != 0 {
		t.Fatalf("out-of-bounds boxer got %d goals, want 0", goalsOut)
	}
	var evOut int
	if err := h.db.QueryRowContext(h.ctx, `
		SELECT COUNT(*) FROM world_events WHERE actor_boxer_id = $1 AND type = 'goal_setback_comeback'`, int(outBoxer)).Scan(&evOut); err != nil {
		t.Fatalf("count out events: %v", err)
	}
	if evOut != 0 {
		t.Fatalf("out-of-bounds boxer got %d comeback events, want 0", evOut)
	}
}

func TestSetback_RetiredNoOp(t *testing.T) {
	h := newSetbackHarness(t)
	now := setbackFixedNow
	retiredBoxer := h.newAIBoxer("SB AI Retired", 35, 10, 20, 60)
	h.seedPersona(retiredBoxer, 40, 50, 40, 70)
	if _, err := h.db.ExecContext(h.ctx, `UPDATE boxers SET retired_at = $2 WHERE id = $1`, int(retiredBoxer), now.Add(-time.Hour)); err != nil {
		t.Fatalf("retire boxer: %v", err)
	}
	opp := h.newAIBoxer("SB Retired Opp", 27, 5, 5, 60)
	fightID := h.seedLoss(retiredBoxer, opp, now.Add(-time.Hour), 2, 40)

	if err := h.svc.OnFightCompleted(h.ctx, retiredBoxer, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}
	if n := h.countSetbacks(retiredBoxer); n != 0 {
		t.Fatalf("retired boxer setback rows = %d, want 0", n)
	}
	if n := h.countDecisions(retiredBoxer); n != 0 {
		t.Fatalf("retired boxer decisions = %d, want 0", n)
	}
}
