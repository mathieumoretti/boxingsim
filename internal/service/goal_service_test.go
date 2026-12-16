package service

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// setupGoalsTest creates a fresh migrated database with an AI candidate boxer
// and an opponent boxer.
func setupGoalsTest(t *testing.T) (*sql.DB, domain.BoxerID, domain.BoxerID) {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "goalsvc", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	var userID int
	err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ($1, $2, $3, NOW(), NOW()) RETURNING id`,
		"goals_user", "goals@example.com", "hashed").Scan(&userID)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxerStore := store.NewBoxerStore(testDB)
	var boxers []domain.BoxerID
	for _, name := range []string{"Goal AI Boxer", "Goal Opponent"} {
		b := &model.Boxer{
			UserID: userID, Name: name,
			Energy: 100.0, Health: 100.0,
			Strength: 70.0, Defense: 60.0, Agility: 80.0,
			Level: 5,
		}
		if err := boxerStore.Create(ctx, b); err != nil {
			t.Fatalf("create boxer %q: %v", name, err)
		}
		boxers = append(boxers, domain.BoxerID(b.ID))
	}
	return testDB, boxers[0], boxers[1]
}

func makeGoalsAIBoxer(t *testing.T, testDB *sql.DB, boxerID int) {
	t.Helper()
	err := store.NewPersonaStore(testDB).Upsert(context.Background(), &model.Persona{
		BoxerID:    boxerID,
		Archetype:  "grinder",
		Aggression: 50,
		Discipline: 60,
		Ambition:   70,
		Caution:    40,
		Potential:  80,
	})
	if err != nil {
		t.Fatalf("upsert persona: %v", err)
	}
}

// setWins updates the boxer's career wins directly (simulating the record the
// fight pipeline would have written).
func setWins(t *testing.T, testDB *sql.DB, boxerID domain.BoxerID, wins int) {
	t.Helper()
	boxerStore := store.NewBoxerStore(testDB)
	b, err := boxerStore.GetByID(context.Background(), boxerID)
	if err != nil {
		t.Fatalf("get boxer: %v", err)
	}
	b.Wins = wins
	if err := boxerStore.Update(context.Background(), b); err != nil {
		t.Fatalf("set wins: %v", err)
	}
}

// createCompletedWin creates a completed fight that the winner boxer won.
func createCompletedWin(t *testing.T, testDB *sql.DB, winner, loser domain.BoxerID) int {
	t.Helper()
	fightStore := store.NewFightStore(testDB)
	ctx := context.Background()
	scheduled := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	fid, err := fightStore.Create(ctx, winner, loser, &scheduled, 3)
	if err != nil {
		t.Fatalf("create fight: %v", err)
	}
	if err := fightStore.SetWinner(ctx, fid, winner); err != nil {
		t.Fatalf("set winner: %v", err)
	}
	if err := fightStore.UpdateStatus(ctx, fid, string(model.FightStatusCompleted)); err != nil {
		t.Fatalf("complete fight: %v", err)
	}
	return int(fid)
}

func newGoalService(t *testing.T, testDB *sql.DB, minActive, maxActive int) *GoalService {
	t.Helper()
	return NewGoalService(
		testDB,
		store.NewBoxerStore(testDB),
		store.NewPersonaStore(testDB),
		store.NewFightStore(testDB),
		store.NewRankingsStore(testDB),
		store.NewGoalStore(testDB),
		30*24*time.Hour,
		minActive, maxActive,
		*logger.New("goals_test"),
	)
}

func insertGoal(t *testing.T, testDB *sql.DB, boxerID domain.BoxerID, typ string, params map[string]any, now time.Time) int {
	t.Helper()
	gs := store.NewGoalStore(testDB)
	id, err := gs.Insert(context.Background(), int(boxerID), model.Goal{
		Type: typ, Params: params, Priority: 1.0,
	}, now)
	if err != nil {
		t.Fatalf("insert goal %s: %v", typ, err)
	}
	return id
}

func countGoalsDecisions(t *testing.T, testDB *sql.DB, boxerID int) int {
	t.Helper()
	var n int
	err := testDB.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM ai_decisions WHERE boxer_id = $1 AND subsystem = 'goals'`, boxerID).
		Scan(&n)
	if err != nil {
		t.Fatalf("count decisions: %v", err)
	}
	return n
}

func TestGoalService_NonAIIsNoop(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	svc := newGoalService(t, testDB, 1, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	fightID := createCompletedWin(t, testDB, aiID, oppID)

	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted on non-AI boxer: %v", err)
	}
	if err := svc.SelectInitialForBoxer(ctx, aiID, now); err != nil {
		t.Fatalf("SelectInitialForBoxer on non-AI boxer: %v", err)
	}

	if n, _ := store.NewGoalStore(testDB).CountActive(ctx, int(aiID)); n != 0 {
		t.Fatalf("non-AI boxer active goals = %d, want 0", n)
	}
	if n := countGoalsDecisions(t, testDB, int(aiID)); n != 0 {
		t.Fatalf("non-AI boxer goals decision rows = %d, want 0", n)
	}
}

func TestGoalService_OnFightCompleted_AppliesAchievementOnce(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	svc := newGoalService(t, testDB, 1, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	goalID := insertGoal(t, testDB, aiID, "record_target", map[string]any{"wins": 5}, now)
	// Post-fight record: the boxer now holds 5 wins (target reached).
	setWins(t, testDB, aiID, 5)
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	gs := store.NewGoalStore(testDB)
	g, err := gs.GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("get goal: %v", err)
	}
	if g.Status != model.GoalAchieved {
		t.Fatalf("goal status = %s, want achieved", g.Status)
	}
	if g.ResolutionNote == nil || *g.ResolutionNote == "" {
		t.Fatalf("achieved goal must carry a resolution note")
	}
	if g.ResolvedAt == nil || g.ResolvedAt.IsZero() {
		t.Fatalf("achieved goal must carry resolved_at")
	}

	var action string
	err = testDB.QueryRowContext(ctx, `
		SELECT action FROM ai_decisions
		WHERE boxer_id = $1 AND subsystem = 'goals' AND inputs->>'fight_id' = $2`,
		int(aiID), strconv.Itoa(fightID)).Scan(&action)
	if err != nil {
		t.Fatalf("read decision row: %v", err)
	}
	if action != "post_fight" {
		t.Fatalf("decision action = %q, want post_fight", action)
	}
	if n := countGoalsDecisions(t, testDB, int(aiID)); n != 1 {
		t.Fatalf("goals decision rows = %d, want 1", n)
	}

	// Event reprocessing: idempotent, no state change, no second log row.
	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("reprocessed OnFightCompleted: %v", err)
	}
	g2, err := gs.GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("get goal after reprocess: %v", err)
	}
	if g2.Status != g.Status || !g2.ResolvedAt.Equal(*g.ResolvedAt) {
		t.Fatalf("reprocess changed the resolved goal: %+v -> %+v", g, g2)
	}
	if n := countGoalsDecisions(t, testDB, int(aiID)); n != 1 {
		t.Fatalf("goals decision rows after reprocess = %d, want 1", n)
	}
}

func TestGoalService_ReSelectionRestoresMinActive(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	svc := newGoalService(t, testDB, 1, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Three active goals, all resolvable by the same win.
	ids := []int{
		insertGoal(t, testDB, aiID, "record_target", map[string]any{"wins": 5}, now),
		insertGoal(t, testDB, aiID, "win_streak_target", map[string]any{"streak": 1}, now),
		insertGoal(t, testDB, aiID, "rival_challenge", map[string]any{"boxer_id": int(oppID)}, now),
	}
	setWins(t, testDB, aiID, 5)
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	gs := store.NewGoalStore(testDB)
	for _, id := range ids {
		g, err := gs.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("get goal %d: %v", id, err)
		}
		if g.Status != model.GoalAchieved {
			t.Fatalf("goal %d status = %s, want achieved", id, g.Status)
		}
	}

	n, err := gs.CountActive(ctx, int(aiID))
	if err != nil {
		t.Fatalf("count active: %v", err)
	}
	if n < 1 {
		t.Fatalf("active goals after re-selection = %d, want >= 1 (minActive=1)", n)
	}

	var selectedLen int
	err = testDB.QueryRowContext(ctx, `
		SELECT COALESCE(jsonb_array_length(inputs->'selected'), 0)
		FROM ai_decisions
		WHERE boxer_id = $1 AND subsystem = 'goals' AND action = 'post_fight'`,
		int(aiID)).Scan(&selectedLen)
	if err != nil {
		t.Fatalf("read decision selected: %v", err)
	}
	if selectedLen < 1 {
		t.Fatalf("decision inputs->'selected' = %d entries, want >= 1", selectedLen)
	}
}

// A goal inserted through the production path must not be abandoned as
// "expired" by the first post-fight evaluation at live world-clock game time
// (which runs ahead of the wall clock). Regression for final-review C1:
// wall-clock created_at vs game-time evaluation expired every goal on its
// first evaluation, making "achieved" unreachable.
func TestGoalService_FreshGoalSurvivesEvaluationAtGameTime(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	svc := newGoalService(t, testDB, 1, 3)
	ctx := context.Background()

	gameNow, err := (&model.WorldClockModel{}).GetCurrentGameTime(ctx, testDB)
	if err != nil || gameNow.IsZero() {
		t.Fatalf("read world clock: %v", err)
	}

	// The opponent holds a better record, so the rank_target is out of reach
	// and can only be resolved by max-age expiry.
	setWins(t, testDB, oppID, 10)
	goalID := insertGoal(t, testDB, aiID, "rank_target", map[string]any{"criterion": "overall", "rank": 1}, gameNow)

	fightID := createCompletedWin(t, testDB, aiID, oppID)
	if err := svc.OnFightCompleted(ctx, aiID, fightID, gameNow); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	g, err := store.NewGoalStore(testDB).GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if g.Status != model.GoalActive {
		note := ""
		if g.ResolutionNote != nil {
			note = *g.ResolutionNote
		}
		t.Fatalf("fresh goal resolved as %q (note %q) at world-clock game time, want active", g.Status, note)
	}
}

func TestGoalService_UnrankedBoxerNoPanic(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	svc := newGoalService(t, testDB, 1, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// The opponent holds a far better record, so the AI boxer is not rank 1
	// and the rank_target stays out of reach (rank resolves to 0 or a
	// position above the target â€” either way Evaluate must not panic).
	setWins(t, testDB, oppID, 10)
	goalID := insertGoal(t, testDB, aiID, "rank_target", map[string]any{"criterion": "overall", "rank": 1}, now)
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted for unranked boxer: %v", err)
	}

	g, err := store.NewGoalStore(testDB).GetByID(ctx, goalID)
	if err != nil {
		t.Fatalf("get goal: %v", err)
	}
	if g.Status != model.GoalActive {
		t.Fatalf("unmet rank_target status = %s, want active", g.Status)
	}
}

func TestGoalService_SupersessionOnReSelection(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	makeGoalsAIBoxer(t, testDB, int(aiID))
	// minActive=2 so that after one of two goals resolves, re-selection is
	// forced (remaining = 1 < 2).
	svc := newGoalService(t, testDB, 2, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	achievedID := insertGoal(t, testDB, aiID, "record_target", map[string]any{"wins": 5}, now)
	stillActiveID := insertGoal(t, testDB, aiID, "rank_target", map[string]any{"criterion": "overall", "rank": 1}, now)

	setWins(t, testDB, aiID, 5)
	setWins(t, testDB, oppID, 10) // boxer ranks below 1, so the rank_target stays active
	fightID := createCompletedWin(t, testDB, aiID, oppID)

	if err := svc.OnFightCompleted(ctx, aiID, fightID, now); err != nil {
		t.Fatalf("OnFightCompleted: %v", err)
	}

	gs := store.NewGoalStore(testDB)
	achieved, err := gs.GetByID(ctx, achievedID)
	if err != nil {
		t.Fatalf("get achieved goal: %v", err)
	}
	if achieved.Status != model.GoalAchieved {
		t.Fatalf("record_target status = %s, want achieved", achieved.Status)
	}

	still, err := gs.GetByID(ctx, stillActiveID)
	if err != nil {
		t.Fatalf("get superseded goal: %v", err)
	}
	if still.Status != model.GoalAbandoned {
		t.Fatalf("stale rank_target status = %s, want abandoned", still.Status)
	}
	if still.ResolutionNote == nil || !strings.Contains(*still.ResolutionNote, "superseded") {
		note := "<nil>"
		if still.ResolutionNote != nil {
			note = *still.ResolutionNote
		}
		t.Fatalf("stale rank_target note = %q, want it to mention supersession", note)
	}

	var activeRankTargets int
	err = testDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM goals
		WHERE boxer_id = $1 AND type = 'rank_target' AND status = 'active'`,
		int(aiID)).Scan(&activeRankTargets)
	if err != nil {
		t.Fatalf("count active rank targets: %v", err)
	}
	if activeRankTargets != 1 {
		t.Fatalf("active rank_targets = %d, want exactly 1 (fresh selection)", activeRankTargets)
	}
}
