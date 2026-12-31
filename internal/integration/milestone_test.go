//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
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

// MAT-199: the post-fight career milestone pipeline on an isolated DB. Tests
// drive MilestoneService directly (the worker wiring mirrors the setback
// service's); each uses a hand-seeded completed fight so the outcome, method
// and stored pre-ranks are exactly what the test wants to exercise.

type careerMilestoneHarness struct {
	t        *testing.T
	ctx      context.Context
	db       *sql.DB
	boxers   *store.BoxerStore
	personas *store.PersonaStore
	fights   *store.FightStore
	mile     *store.MilestoneStore
	wes      *store.WorldEventStore
	svc      *service.MilestoneService
	lg       logger.Logger
}

func newCareerMilestoneHarness(t *testing.T) *careerMilestoneHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "milestones_e2e", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	h := &careerMilestoneHarness{
		t:        t,
		ctx:      context.Background(),
		db:       testDB,
		boxers:   store.NewBoxerStore(testDB),
		personas: store.NewPersonaStore(testDB),
		fights:   store.NewFightStore(testDB),
		mile:     store.NewMilestoneStore(testDB),
		wes:      store.NewWorldEventStore(testDB),
		lg:       *logger.New("milestones_e2e_test"),
	}
	h.svc = service.NewMilestoneService(
		testDB, h.boxers, h.personas, h.fights, h.mile, h.lg)
	h.svc.SetWorldEvents(h.wes)
	return h
}

// newAIBoxer creates a boxer owned by a fresh user with an explicit career
// record; seedPersona makes it an AI boxer the service will process.
func (h *careerMilestoneHarness) newAIBoxer(name string, wins, losses, knockouts int) domain.BoxerID {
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
		Wins: wins, Losses: losses, Knockouts: knockouts,
	}
	if err := h.boxers.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer %s: %v", name, err)
	}
	return domain.BoxerID(b.ID)
}

func (h *careerMilestoneHarness) seedPersona(boxerID domain.BoxerID) {
	h.t.Helper()
	if err := h.personas.Upsert(h.ctx, &model.Persona{
		BoxerID: int(boxerID), Archetype: "grinder",
		Aggression: 50, Discipline: 50, Ambition: 50, Caution: 50, Potential: 60,
	}); err != nil {
		h.t.Fatalf("upsert persona: %v", err)
	}
}

// seedCompletedFight records a completed fight with the given winner, method
// and pre-rank snapshot, mirroring what the live simulator writes. The boxer
// counter updates (wins/losses/knockouts) mirror the fight-completion
// transaction so the service sees post-fight state.
func (h *careerMilestoneHarness) seedCompletedFight(
	winnerID, loserID domain.BoxerID,
	byKO bool, at time.Time,
	winnerPreRank, loserPreRank int,
) int {
	h.t.Helper()
	st := at.Truncate(time.Microsecond)
	fid, err := h.fights.Create(h.ctx, winnerID, loserID, &st, 3)
	if err != nil {
		h.t.Fatalf("create fight: %v", err)
	}
	method := "decision"
	if byKO {
		method = "knockout"
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW(), updated_at = now(),
		 data = jsonb_build_object('method', $2::text, 'is_knockout', $3::boolean,
		 	'boxer1_pre_rank', $4::int, 'boxer2_pre_rank', $5::int)
		 WHERE id = $6`,
		int(winnerID), method, byKO, winnerPreRank, loserPreRank, int(fid)); err != nil {
		h.t.Fatalf("mark completed: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET wins = wins + 1 WHERE id = $1`, int(winnerID)); err != nil {
		h.t.Fatalf("increment winner wins: %v", err)
	}
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET losses = losses + 1 WHERE id = $1`, int(loserID)); err != nil {
		h.t.Fatalf("increment loser losses: %v", err)
	}
	if byKO {
		if _, err := h.db.ExecContext(h.ctx,
			`UPDATE boxers SET knockouts = knockouts + 1 WHERE id = $1`, int(winnerID)); err != nil {
			h.t.Fatalf("increment winner knockouts: %v", err)
		}
	}
	return int(fid)
}

func (h *careerMilestoneHarness) seedDrawFight(a, b domain.BoxerID, at time.Time) int {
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

func (h *careerMilestoneHarness) milestoneKinds(boxerID domain.BoxerID) []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(h.ctx,
		`SELECT kind FROM boxer_milestones WHERE boxer_id = $1 ORDER BY id`, int(boxerID))
	if err != nil {
		h.t.Fatalf("query milestones: %v", err)
	}
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			h.t.Fatalf("scan milestone: %v", err)
		}
		kinds = append(kinds, k)
	}
	return kinds
}

func (h *careerMilestoneHarness) milestoneEventCount(boxerID domain.BoxerID) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM world_events WHERE type = 'career_milestone' AND actor_boxer_id = $1`,
		int(boxerID)).Scan(&n); err != nil {
		h.t.Fatalf("count milestone events: %v", err)
	}
	return n
}

// TestMilestone_FirstWinE2E: a 0-0 AI boxer winning by decision crosses
// exactly first_win — one audit row, one major world event with the right data.
func TestMilestone_FirstWinE2E(t *testing.T) {
	h := newCareerMilestoneHarness(t)
	winner := h.newAIBoxer("first-win", 0, 0, 0)
	loser := h.newAIBoxer("first-loss", 3, 1, 1)
	h.seedPersona(winner)
	h.seedPersona(loser)

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	// Winner seeded at rank 8, loser unranked (0): the loser's loss carries no
	// rank gap, so it crosses nothing.
	fightID := h.seedCompletedFight(winner, loser, false, now, 8, 0)

	if err := h.svc.OnFightCompleted(h.ctx, winner, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	kinds := h.milestoneKinds(winner)
	if len(kinds) != 1 || kinds[0] != "first_win" {
		t.Fatalf("milestones = %v, want [first_win]", kinds)
	}
	if n := h.milestoneEventCount(winner); n != 1 {
		t.Fatalf("career_milestone events = %d, want 1", n)
	}

	var importance int
	var rawData []byte
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT importance, data FROM world_events WHERE type = 'career_milestone' AND actor_boxer_id = $1`,
		int(winner)).Scan(&importance, &rawData); err != nil {
		t.Fatalf("query event: %v", err)
	}
	if importance != int(world.ImportanceMajor) {
		t.Errorf("importance = %d, want %d (major)", importance, world.ImportanceMajor)
	}
	var data map[string]any
	if err := json.Unmarshal(rawData, &data); err != nil {
		t.Fatalf("unmarshal event data: %v", err)
	}
	if data["kind"] != "first_win" {
		t.Errorf("event data kind = %v, want first_win", data["kind"])
	}

	// The loser (also AI) processed without error and recorded nothing.
	if err := h.svc.OnFightCompleted(h.ctx, loser, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted loser: %v", err)
	}
	if kinds := h.milestoneKinds(loser); len(kinds) != 0 {
		t.Errorf("loser milestones = %v, want none (lost to lower-ranked)", kinds)
	}
}

// TestMilestone_IdempotentReprocess: replaying the same fight event applies
// nothing twice (decision-log anchor guard).
func TestMilestone_IdempotentReprocess(t *testing.T) {
	h := newCareerMilestoneHarness(t)
	winner := h.newAIBoxer("replay-win", 0, 0, 0)
	loser := h.newAIBoxer("replay-loss", 1, 2, 0)
	h.seedPersona(winner)
	h.seedPersona(loser)

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	fightID := h.seedCompletedFight(winner, loser, false, now, 5, 9)

	if err := h.svc.OnFightCompleted(h.ctx, winner, fightID, now); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := h.svc.OnFightCompleted(h.ctx, winner, fightID, now); err != nil {
		t.Fatalf("replay run: %v", err)
	}

	if kinds := h.milestoneKinds(winner); len(kinds) != 1 || kinds[0] != "first_win" {
		t.Fatalf("milestones after replay = %v, want [first_win]", kinds)
	}
	if n := h.milestoneEventCount(winner); n != 1 {
		t.Fatalf("events after replay = %d, want 1", n)
	}
}

// TestMilestone_NoRefireAcrossFights: a kind recorded in an earlier fight does
// not re-fire; a later fight that crosses a new kind records only the new one.
func TestMilestone_NoRefireAcrossFights(t *testing.T) {
	h := newCareerMilestoneHarness(t)
	winner := h.newAIBoxer("career", 0, 0, 0)
	opponent := h.newAIBoxer("opp", 2, 3, 1)
	h.seedPersona(winner)
	h.seedPersona(opponent)

	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Fight 1: first win.
	f1 := h.seedCompletedFight(winner, opponent, false, base, 10, 10)
	if err := h.svc.OnFightCompleted(h.ctx, winner, f1, base); err != nil {
		t.Fatalf("fight 1: %v", err)
	}

	// Fight 2 (two weeks later): another win — no new milestone.
	f2 := h.seedCompletedFight(winner, opponent, false, base.AddDate(0, 0, 14), 10, 10)
	if err := h.svc.OnFightCompleted(h.ctx, winner, f2, base.AddDate(0, 0, 14)); err != nil {
		t.Fatalf("fight 2: %v", err)
	}

	kinds := h.milestoneKinds(winner)
	if len(kinds) != 1 || kinds[0] != "first_win" {
		t.Fatalf("milestones = %v, want [first_win] (no refire)", kinds)
	}
	if n := h.milestoneEventCount(winner); n != 1 {
		t.Fatalf("events = %d, want 1", n)
	}
}

// TestMilestone_NoOpCases: non-AI boxers, retired boxers and draws record
// nothing and return nil.
func TestMilestone_NoOpCases(t *testing.T) {
	h := newCareerMilestoneHarness(t)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	// Non-AI boxer (no persona).
	ai := h.newAIBoxer("ai-subject", 0, 0, 0)
	player := h.newAIBoxer("player-subject", 0, 0, 0)
	h.seedPersona(ai)
	fightID := h.seedCompletedFight(ai, player, false, now, 5, 5)
	if err := h.svc.OnFightCompleted(h.ctx, player, fightID, now); err != nil {
		t.Fatalf("non-AI: %v", err)
	}
	if kinds := h.milestoneKinds(player); len(kinds) != 0 {
		t.Errorf("non-AI milestones = %v, want none", kinds)
	}

	// Retired AI boxer.
	retired := h.newAIBoxer("retired", 20, 5, 10)
	h.seedPersona(retired)
	if _, err := h.db.ExecContext(h.ctx,
		`UPDATE boxers SET retired_at = NOW() WHERE id = $1`, int(retired)); err != nil {
		t.Fatalf("set retired: %v", err)
	}
	fightID2 := h.seedCompletedFight(retired, player, false, now.Add(time.Hour), 3, 8)
	if err := h.svc.OnFightCompleted(h.ctx, retired, fightID2, now.Add(time.Hour)); err != nil {
		t.Fatalf("retired: %v", err)
	}
	if kinds := h.milestoneKinds(retired); len(kinds) != 0 {
		t.Errorf("retired milestones = %v, want none", kinds)
	}

	// Draw fight between two AI boxers. Draws produce no milestones; the
	// service still records one anchor decision row per participant (matching
	// the goal/setback services' one-row-per-fight invariant), so only the
	// milestone rows and world events are pinned to zero here.
	drawA := h.newAIBoxer("draw-a", 4, 4, 2)
	drawB := h.newAIBoxer("draw-b", 4, 4, 2)
	h.seedPersona(drawA)
	h.seedPersona(drawB)
	drawID := h.seedDrawFight(drawA, drawB, now.Add(2*time.Hour))
	if err := h.svc.OnFightCompleted(h.ctx, drawA, drawID, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("draw A: %v", err)
	}
	if err := h.svc.OnFightCompleted(h.ctx, drawB, drawID, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("draw B: %v", err)
	}
	if kinds := h.milestoneKinds(drawA); len(kinds) != 0 {
		t.Errorf("draw A milestones = %v, want none", kinds)
	}
	if kinds := h.milestoneKinds(drawB); len(kinds) != 0 {
		t.Errorf("draw B milestones = %v, want none", kinds)
	}
	var events int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM world_events WHERE type = 'career_milestone'`).Scan(&events); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if events != 0 {
		t.Errorf("career_milestone events = %d, want 0 for no-op cases", events)
	}
}

// TestMilestone_GoldenCareer drives a fresh AI boxer through five seeded
// completed fights and pins the exact milestone set (ticket golden test):
// win → KO win → win → win → loss to higher-ranked.
func TestMilestone_GoldenCareer(t *testing.T) {
	h := newCareerMilestoneHarness(t)
	subject := h.newAIBoxer("golden", 0, 0, 0)
	opponent := h.newAIBoxer("golden-opp", 5, 5, 2)
	h.seedPersona(subject)
	h.seedPersona(opponent)

	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	day := func(d int) time.Time { return base.AddDate(0, 0, d*14) }

	// Fights are seeded and processed in chronological order, exactly as the
	// worker sees them (the streak walk assumes no future fights exist yet).
	run := func(i int, seed func() int) {
		fid := seed()
		if err := h.svc.OnFightCompleted(h.ctx, subject, fid, day(i)); err != nil {
			t.Fatalf("fight %d (%d): %v", i+1, fid, err)
		}
	}

	// Fight 1: first win (decision), opponent ranked higher but subject won.
	run(0, func() int { return h.seedCompletedFight(subject, opponent, false, day(0), 6, 15) })
	// Fight 2: first KO.
	run(1, func() int { return h.seedCompletedFight(subject, opponent, true, day(1), 6, 14) })
	// Fight 3: third consecutive win → streak_3.
	run(2, func() int { return h.seedCompletedFight(subject, opponent, false, day(2), 7, 13) })
	// Fight 4: no new milestone (streak of 4 does not refire).
	run(3, func() int { return h.seedCompletedFight(subject, opponent, false, day(3), 7, 12) })
	// Fight 5: loss to a much higher-ranked boxer (seedCompletedFight puts the
	// winner as boxer1, so the subject is boxer2 here; pre-ranks 4 vs 20 give
	// the subject a rank gap of 16 against the rival).
	f5winner := h.newAIBoxer("golden-rival", 12, 3, 6)
	h.seedPersona(f5winner)
	run(4, func() int { return h.seedCompletedFight(f5winner, subject, false, day(4), 4, 20) })

	got := h.milestoneKinds(subject)
	want := []string{"first_win", "first_ko", "streak_3", "loss_to_higher_ranked"}
	if len(got) != len(want) {
		t.Fatalf("golden milestones = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("golden milestone[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}

	// Exactly one world event per milestone, all major.
	if n := h.milestoneEventCount(subject); n != len(want) {
		t.Fatalf("career_milestone events = %d, want %d", n, len(want))
	}
	var nonMajor int
	if err := h.db.QueryRowContext(h.ctx,
		`SELECT COUNT(*) FROM world_events WHERE type = 'career_milestone' AND actor_boxer_id = $1 AND importance <> 2`,
		int(subject)).Scan(&nonMajor); err != nil {
		t.Fatalf("count non-major: %v", err)
	}
	if nonMajor != 0 {
		t.Errorf("non-major milestone events = %d, want 0", nonMajor)
	}
}
