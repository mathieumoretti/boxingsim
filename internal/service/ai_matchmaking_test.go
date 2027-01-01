package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

var matchmakingNow = domain.FromTime(time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC))

func setupMatchmakingTest(t *testing.T) *sql.DB {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "matchmaking", true)
	if testDB == nil {
		t.Skip("FreshDatabaseWithMigrations returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})
	return testDB
}

// createAIUser creates the shared system user that owns AI boxers (the seed
// does the same: AI boxers are owned by an admin user, user_id NOT NULL).
func createAIUser(t *testing.T, database *sql.DB) int {
	t.Helper()
	var id int
	err := database.QueryRow(`
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ('mm_ai', 'mm-ai@example.com', 'hashed', NOW(), NOW())
		RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatalf("create AI user: %v", err)
	}
	return id
}

// createAIBoxer inserts an AI boxer (owned by the shared AI user, with a
// persona added by the caller) at the given level/fatigue/health.
func createAIBoxer(t *testing.T, database *sql.DB, aiUserID int, name string, level int, fatigue, health float64) int {
	t.Helper()
	var id int
	err := database.QueryRow(`
		INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level, fatigue_score)
		VALUES ($1, $2, 0, 0, $3, 100, 70, 60, 80, $4, $5)
		RETURNING id`, aiUserID, name, health, level, fatigue).Scan(&id)
	if err != nil {
		t.Fatalf("create AI boxer %q: %v", name, err)
	}
	return id
}

func addPersona(t *testing.T, database *sql.DB, boxerID int, aggression, caution float64) {
	t.Helper()
	err := store.NewPersonaStore(database).Upsert(context.Background(), &model.Persona{
		BoxerID: boxerID, Archetype: "grinder",
		Aggression: aggression, Discipline: 60, Ambition: 70,
		Caution: caution, Potential: 80,
	})
	if err != nil {
		t.Fatalf("upsert persona %d: %v", boxerID, err)
	}
}

func addGoal(t *testing.T, database *sql.DB, boxerID int, typ string, params map[string]any) {
	t.Helper()
	_, err := store.NewGoalStore(database).Insert(context.Background(), boxerID, model.Goal{
		Type: typ, Params: params, Priority: 1.0,
	}, time.Now())
	if err != nil {
		t.Fatalf("insert goal %s for %d: %v", typ, boxerID, err)
	}
}

func setBoxer(t *testing.T, database *sql.DB, boxerID int, mutate func(*model.Boxer)) {
	t.Helper()
	bs := store.NewBoxerStore(database)
	b, err := bs.GetByID(context.Background(), domain.BoxerID(boxerID))
	if err != nil {
		t.Fatalf("get boxer %d: %v", boxerID, err)
	}
	mutate(b)
	if err := bs.Update(context.Background(), b); err != nil {
		t.Fatalf("update boxer %d: %v", boxerID, err)
	}
}

// addScheduledFight books a scheduled fight between the two boxers at a time
// in the future (relative to both the fixed test game time and wall clock).
func addScheduledFight(t *testing.T, database *sql.DB, boxerA, boxerB int) {
	t.Helper()
	scheduled := time.Date(2027, 1, 15, 18, 0, 0, 0, time.UTC)
	if _, err := store.NewFightStore(database).Create(context.Background(), domain.BoxerID(boxerA), domain.BoxerID(boxerB), &scheduled, 3); err != nil {
		t.Fatalf("create scheduled fight: %v", err)
	}
}

// addRestEvent gives the boxer an unprocessed rest event in the future, which
// is_active_rest in db.FindOpponents treats as "currently resting".
func addRestEvent(t *testing.T, database *sql.DB, boxerID int) {
	t.Helper()
	if _, err := database.Exec(`
		INSERT INTO scheduled_events (boxer_id, event_type, event_time, processed)
		VALUES ($1, 'rest', NOW() + interval '2 hours', FALSE)`, boxerID); err != nil {
		t.Fatalf("insert rest event for %d: %v", boxerID, err)
	}
}

// newMatchmakingService wires the service with the setback store and the
// default upset gap (the worker passes its configured rules; tests pin the
// world default of 3).
func newMatchmakingService(t *testing.T, database *sql.DB) *MatchmakingService {
	t.Helper()
	svc := NewMatchmakingService(
		database,
		store.NewBoxerStore(database),
		store.NewPersonaStore(database),
		store.NewGoalStore(database),
		store.NewFightStore(database),
		store.NewRankingsStore(database),
		store.NewSetbackStore(database),
		world.DefaultImportanceRules.UpsetMinRankGap,
		*logger.New("matchmaking_test"),
	)
	svc.SetRivalryStore(store.NewRivalryStore(database)) // MAT-205
	return svc
}

// createAIBoxerWithWins inserts an AI boxer with an explicit career record so a
// test can place it deterministically in the power-score ranking
// (score = wins*2 + knockouts + level*3).
func createAIBoxerWithWins(t *testing.T, database *sql.DB, aiUserID int, name string, level, wins, losses int) int {
	t.Helper()
	var id int
	err := database.QueryRow(`
		INSERT INTO boxers (user_id, name, position_x, position_y, health, energy, strength, defense, agility, level, fatigue_score, wins, losses)
		VALUES ($1, $2, 0, 0, 100, 100, 70, 60, 80, $3, 0, $4, $5)
		RETURNING id`, aiUserID, name, level, wins, losses).Scan(&id)
	if err != nil {
		t.Fatalf("create AI boxer %q: %v", name, err)
	}
	return id
}

// setAvoidance sets the MAT-198 high-risk-avoidance flag directly (the service
// path is covered by the setback integration tests; here the flag is fixture
// state).
func setAvoidance(t *testing.T, database *sql.DB, boxerID int, until time.Time) {
	t.Helper()
	ctx := context.Background()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := store.NewSetbackStore(database).SetAvoidanceTx(ctx, tx, boxerID, until); err != nil {
		t.Fatalf("set avoidance: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

// readyPair creates a ready AI subject (persona + rank_target goal) and a
// ready AI candidate within the level band.
func readyPair(t *testing.T, database *sql.DB, aiUserID int) (subject, candidate int) {
	t.Helper()
	subject = createAIBoxer(t, database, aiUserID, "MM Subject", 10, 0, 100)
	candidate = createAIBoxer(t, database, aiUserID, "MM Candidate", 10, 0, 100)
	addPersona(t, database, subject, 50, 50)
	addPersona(t, database, candidate, 50, 50)
	addGoal(t, database, subject, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	return subject, candidate
}

type decisionRow struct {
	Action     string
	Version    string
	Reason     string
	OpponentID string // inputs->>'opponent_id' ("" if absent)
	Anchor     string
	Candidates []struct {
		ID      int     `json:"id"`
		Utility float64 `json:"utility"`
	}
	UtilitiesRaw string
}

func lastDecision(t *testing.T, database *sql.DB, boxerID int) decisionRow {
	t.Helper()
	var row decisionRow
	var utilities, inputs []byte
	err := database.QueryRow(`
		SELECT action, engine_version, utilities, inputs
		FROM ai_decisions
		WHERE boxer_id = $1 AND subsystem = 'matchmaking'
		ORDER BY id DESC LIMIT 1`, boxerID).
		Scan(&row.Action, &row.Version, &utilities, &inputs)
	if err != nil {
		t.Fatalf("no matchmaking decision row for boxer %d: %v", boxerID, err)
	}
	row.UtilitiesRaw = string(utilities)
	var doc struct {
		Reason     string `json:"reason"`
		OpponentID any    `json:"opponent_id"`
		Anchor     string `json:"anchor"`
		Candidates []struct {
			ID      int     `json:"id"`
			Utility float64 `json:"utility"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(inputs, &doc); err != nil {
		t.Fatalf("parse decision inputs: %v", err)
	}
	row.Reason = doc.Reason
	if doc.OpponentID != nil {
		row.OpponentID = fmt.Sprintf("%v", doc.OpponentID)
	}
	row.Anchor = doc.Anchor
	row.Candidates = doc.Candidates
	return row
}

func runMatchmaking(t *testing.T, svc *MatchmakingService, boxerID int) Outcome {
	t.Helper()
	outcome, err := svc.Run(context.Background(), boxerID, matchmakingNow)
	if err != nil {
		t.Fatalf("Run(%d) error: %v", boxerID, err)
	}
	return outcome
}

func assertSkip(t *testing.T, database *sql.DB, subject int, wantReason string, outcome Outcome) {
	t.Helper()
	if outcome.OpponentID != 0 {
		t.Fatalf("OpponentID = %d, want 0 (reason %q)", outcome.OpponentID, wantReason)
	}
	if outcome.Reason != wantReason {
		t.Fatalf("Reason = %q, want %q", outcome.Reason, wantReason)
	}
	row := lastDecision(t, database, subject)
	if row.Action != "skip" {
		t.Fatalf("decision action = %q, want skip", row.Action)
	}
	if row.Reason != wantReason {
		t.Fatalf("logged reason = %q, want %q", row.Reason, wantReason)
	}
}

func TestRun_ReadinessGates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		reason string
		mutate func(t *testing.T, database *sql.DB, subject int)
	}{
		{
			name:   "retired",
			reason: "retired",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				// retired_at is only ever set by the retirement path (BoxerStore.Update
				// does not persist it), so the fixture writes it directly.
				if _, err := database.Exec(`UPDATE boxers SET retired_at = NOW() WHERE id = $1`, subject); err != nil {
					t.Fatalf("set retired_at: %v", err)
				}
			},
		},
		{
			name:   "forced_rest",
			reason: "forced_rest",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				// forced_rest_until is a wall-clock deadline (MAT-96 clock
				// split): the gate compares it against wall now, not game time.
				wallLater := time.Now().Add(48 * time.Hour)
				setBoxer(t, database, subject, func(b *model.Boxer) { b.ForcedRestUntil = &wallLater })
			},
		},
		{
			name:   "fatigued",
			reason: "fatigued",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				setBoxer(t, database, subject, func(b *model.Boxer) { b.FatigueScore = 85 })
			},
		},
		{
			name:   "unhealthy",
			reason: "unhealthy",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				setBoxer(t, database, subject, func(b *model.Boxer) { b.Health = 20 })
			},
		},
		{
			// Exactly at the canonical availability thresholds (MAT-191):
			// fatigue == ExhaustionThreshold blocks, health == MinHealthThreshold
			// passes the state check.
			name:   "fatigued_at_exact_threshold",
			reason: "fatigued",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				setBoxer(t, database, subject, func(b *model.Boxer) { b.FatigueScore = availability.ExhaustionThreshold })
			},
		},
		{
			name:   "unhealthy_at_exact_threshold",
			reason: "unhealthy",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				setBoxer(t, database, subject, func(b *model.Boxer) { b.Health = availability.MinHealthThreshold - 1 })
			},
		},
		{
			name:   "not_ai",
			reason: "not_ai",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				if _, err := database.Exec(`DELETE FROM personas WHERE boxer_id = $1`, subject); err != nil {
					t.Fatalf("delete persona: %v", err)
				}
			},
		},
		{
			name:   "no_goals",
			reason: "no_goals",
			mutate: func(t *testing.T, database *sql.DB, subject int) {
				if _, err := database.Exec(`DELETE FROM goals WHERE boxer_id = $1`, subject); err != nil {
					t.Fatalf("delete goals: %v", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database := setupMatchmakingTest(t)
			aiUserID := createAIUser(t, database)
			subject, _ := readyPair(t, database, aiUserID)
			tc.mutate(t, database, subject)
			svc := newMatchmakingService(t, database)
			assertSkip(t, database, subject, tc.reason, runMatchmaking(t, svc, subject))
		})
	}
}

func TestRun_UpcomingFightLogsSkip(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject, candidate := readyPair(t, database, aiUserID)
	addScheduledFight(t, database, subject, candidate)
	svc := newMatchmakingService(t, database)
	assertSkip(t, database, subject, "upcoming_fight", runMatchmaking(t, svc, subject))
}

func TestRun_RestingCandidateExcluded(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "MM Subject", 10, 0, 100)
	resting := createAIBoxer(t, database, aiUserID, "MM Resting", 10, 0, 100)
	healthy := createAIBoxer(t, database, aiUserID, "MM Healthy", 10, 0, 100)
	addPersona(t, database, subject, 50, 50)
	addPersona(t, database, resting, 50, 50)
	addPersona(t, database, healthy, 50, 50)
	addGoal(t, database, subject, "rival_challenge", map[string]any{"boxer_id": healthy})
	addRestEvent(t, database, resting)
	svc := newMatchmakingService(t, database)

	outcome := runMatchmaking(t, svc, subject)
	if outcome.OpponentID != healthy {
		t.Fatalf("OpponentID = %d, want %d (healthy candidate)", outcome.OpponentID, healthy)
	}
	row := lastDecision(t, database, subject)
	for _, c := range row.Candidates {
		if c.ID == resting {
			t.Fatalf("resting candidate %d appears in logged candidates: %+v", resting, row.Candidates)
		}
	}
}

func TestRun_SelectionAndDecisionRow(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "MM Subject", 10, 0, 100)
	candidateA := createAIBoxer(t, database, aiUserID, "MM Candidate A", 10, 0, 100)
	candidateB := createAIBoxer(t, database, aiUserID, "MM Candidate B", 10, 0, 100)
	addPersona(t, database, subject, 50, 50)
	addPersona(t, database, candidateA, 50, 50)
	addPersona(t, database, candidateB, 50, 50)
	addGoal(t, database, subject, "rival_challenge", map[string]any{"boxer_id": candidateB})
	svc := newMatchmakingService(t, database)

	outcome := runMatchmaking(t, svc, subject)
	if outcome.OpponentID != candidateB {
		t.Fatalf("OpponentID = %d, want %d (rival target)", outcome.OpponentID, candidateB)
	}

	row := lastDecision(t, database, subject)
	if row.Action != "select_opponent" {
		t.Fatalf("action = %q, want select_opponent", row.Action)
	}
	if row.Version != "1.0.0" {
		t.Fatalf("engine_version = %q, want 1.0.0", row.Version)
	}
	if row.UtilitiesRaw == "" || row.UtilitiesRaw == "{}" || row.UtilitiesRaw == "null" {
		t.Fatalf("utilities = %q, want non-empty", row.UtilitiesRaw)
	}
	if row.OpponentID != fmt.Sprintf("%d", candidateB) {
		t.Fatalf("inputs opponent_id = %q, want %d", row.OpponentID, candidateB)
	}
	wantAnchor := fmt.Sprintf("mm-%d-%d", subject, time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC).Unix()/3600)
	if row.Anchor != wantAnchor {
		t.Fatalf("anchor = %q, want %q", row.Anchor, wantAnchor)
	}
	ids := make([]string, 0, len(row.Candidates))
	for _, c := range row.Candidates {
		if c.ID == subject {
			t.Fatalf("subject %d appears in its own candidate vector", subject)
		}
		ids = append(ids, fmt.Sprintf("%d", c.ID))
	}
	joined := strings.Join(ids, ",")
	if !strings.Contains(joined, fmt.Sprintf("%d", candidateA)) || !strings.Contains(joined, fmt.Sprintf("%d", candidateB)) {
		t.Fatalf("candidates = [%s], want both %d and %d", joined, candidateA, candidateB)
	}
}

func TestRun_NoEligibleCandidatesLogsSkip(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "MM Subject", 10, 0, 100)
	createAIBoxer(t, database, aiUserID, "MM Far Away", 30, 0, 100) // outside the ±5 level band
	addPersona(t, database, subject, 50, 50)
	addGoal(t, database, subject, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	svc := newMatchmakingService(t, database)

	outcome := runMatchmaking(t, svc, subject)
	if outcome.OpponentID != 0 {
		t.Fatalf("OpponentID = %d, want 0", outcome.OpponentID)
	}
	if outcome.Reason != "no_candidates" && outcome.Reason != "no_eligible" {
		t.Fatalf("Reason = %q, want no_candidates or no_eligible", outcome.Reason)
	}
	row := lastDecision(t, database, subject)
	if row.Action != "skip" {
		t.Fatalf("action = %q, want skip", row.Action)
	}
	if row.Reason != outcome.Reason {
		t.Fatalf("logged reason = %q, want %q", row.Reason, outcome.Reason)
	}
}

func TestRunBatch_BoundedOrder(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	var ids []int
	for _, name := range []string{"MM Batch A", "MM Batch B", "MM Batch C", "MM Batch D"} {
		id := createAIBoxer(t, database, aiUserID, name, 10, 0, 100)
		addPersona(t, database, id, 50, 50)
		addGoal(t, database, id, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
		ids = append(ids, id)
	}
	sort.Ints(ids) // serial ids, but sort defensively
	svc := newMatchmakingService(t, database)

	outcomes, err := svc.RunBatch(context.Background(), ids, matchmakingNow, 2)
	if err != nil {
		t.Fatalf("RunBatch: %v", err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("len(outcomes) = %d, want 2 (maxPerRun cap)", len(outcomes))
	}
	if outcomes[0].BoxerID != ids[0] || outcomes[1].BoxerID != ids[1] {
		t.Fatalf("processed [%d, %d], want the two lowest ids [%d, %d] in order",
			outcomes[0].BoxerID, outcomes[1].BoxerID, ids[0], ids[1])
	}
	for _, o := range outcomes {
		if o.OpponentID == 0 {
			t.Fatalf("boxer %d: no selection (reason %q), expected a ready pick", o.BoxerID, o.Reason)
		}
	}
}

// MAT-198 §3: while the high-risk-avoidance flag is active, candidates ranked
// better than the subject by >= UpsetMinRankGap are dropped; if only
// high-risk candidates remain, the run skips with reason "avoid_high_risk";
// after the flag expires in game time the candidate is admitted again.
//
// Ranks here are power-score ranks over the WHOLE active roster (rank 1 = best),
// so a meaningful gap needs enough fillers to push the subject's rank past the
// upset threshold: the subject sits at rank 7 with six level-10 fillers ranked
// above it, and the high-risk candidate at rank 2 — a 5-place gap, well past
// the default gap of 3. A single nearby rival (rank 6) is only 1 place better
// and must NOT be treated as high-risk.
func TestRun_AvoidanceFiltersHighRiskCandidates(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)

	// Subject: level 10, 2 wins -> power score 4 + 0 + 30 = 34 (rank 7 below).
	subject := createAIBoxerWithWins(t, database, aiUserID, "MM Avoid Subject", 10, 2, 0)
	addPersona(t, database, subject, 50, 70) // caution >= 60 persona
	addGoal(t, database, subject, "rank_target", map[string]any{"criterion": "overall", "rank": 5})

	// A "high-risk" candidate is one ranked better than the subject by >= the
	// upset gap (default 3): its rank number is at least 3 SMALLER. The subject
	// must therefore sit low in the ranking for any candidate to qualify, so the
	// roster seeds enough higher-ranked boxers to push it down, then asserts the
	// resulting ranks rather than assuming them (power score = wins*2 + knockouts
	// + level*3 over the whole active roster).
	for i := range 6 {
		id := createAIBoxerWithWins(t, database, aiUserID, fmt.Sprintf("MM High %d", i), 10, 20+i, 0)
		addPersona(t, database, id, 50, 50)
	}
	// `near` sits one place BELOW the subject (score 32 vs 34): within the gap, so
	// never high-risk. `filler` is well below; `top` far above.
	near := createAIBoxerWithWins(t, database, aiUserID, "MM Near", 10, 1, 0)     // score 32
	filler := createAIBoxerWithWins(t, database, aiUserID, "MM Filler", 10, 0, 0) // score 30
	top := createAIBoxerWithWins(t, database, aiUserID, "MM Top", 10, 40, 1)      // score 110
	addPersona(t, database, near, 50, 50)
	addPersona(t, database, filler, 50, 50)
	addPersona(t, database, top, 50, 50)

	svc := newMatchmakingService(t, database)
	now := matchmakingNow.AsTime()

	// Pin the rank relationships this test depends on: the subject is ranked at
	// least upsetGap places below `top` (so `top` is high-risk) and `near` is
	// within the gap of it (so `near` is not).
	rankOf := func(id int) int {
		pos, err := svc.rankingsStore.GetRankingByPosition(context.Background(), id, model.RankingByPowerScore)
		if err != nil || pos == nil {
			t.Fatalf("rank lookup for %d: %v", id, err)
		}
		return pos.Rank
	}
	subjectRank, topRank, nearRank := rankOf(subject), rankOf(top), rankOf(near)
	gap := world.DefaultImportanceRules.UpsetMinRankGap
	if subjectRank-topRank < gap {
		t.Fatalf("fixture: subject rank %d is only %d places below top rank %d, want >= %d",
			subjectRank, subjectRank-topRank, topRank, gap)
	}
	// `near` must be within the gap of the subject (or below it), i.e. NOT
	// ranked >= gap places better: its rank number is > subjectRank - gap.
	if nearRank <= subjectRank-gap {
		t.Fatalf("fixture: `near` (rank %d) is unexpectedly high-risk vs subject rank %d (gap %d)",
			nearRank, subjectRank, gap)
	}

	// (a) Flag inactive: every candidate is eligible; the subject picks one.
	base := runMatchmaking(t, svc, subject)
	if base.OpponentID == 0 {
		t.Fatalf("baseline run selected nobody (reason %q), want a selection", base.Reason)
	}

	// (b) Flag active: every candidate ranked >= gap places above the subject is
	// dropped; the ones within the gap (and below it) stay selectable.
	setAvoidance(t, database, subject, now.Add(28*24*time.Hour))
	out := runMatchmaking(t, svc, subject)
	if out.OpponentID == top {
		t.Fatalf("avoidance active but high-risk candidate %d was selected", top)
	}
	if out.OpponentID != near && out.OpponentID != filler {
		t.Fatalf("OpponentID = %d, want %d or %d (the non-high-risk candidates)", out.OpponentID, near, filler)
	}
	row := lastDecision(t, database, subject)
	for _, c := range row.Candidates {
		if c.ID == top {
			t.Fatalf("high-risk candidate %d appears in logged candidates: %+v", top, row.Candidates)
		}
	}

	// (c) Flag active with only high-risk candidates left: rest events (which
	// filter candidacy without shifting ranks, unlike retirement) exclude every
	// candidate except `top`. The sole remaining candidate is verified >= gap
	// places above, so the run must skip "avoid_high_risk" rather than pick it.
	rows, err := database.Query(`SELECT id FROM boxers WHERE id NOT IN ($1, $2)`, subject, top)
	if err != nil {
		t.Fatalf("list candidates: %v", err)
	}
	var others []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan candidate: %v", err)
		}
		others = append(others, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close rows: %v", err)
	}
	for _, id := range others {
		addRestEvent(t, database, id)
	}
	only := runMatchmaking(t, svc, subject)
	assertSkip(t, database, subject, "avoid_high_risk", only)

	// (d) Flag expires in game time: the high-risk candidate is admitted again.
	setAvoidance(t, database, subject, now.Add(-time.Hour)) // already expired
	back := runMatchmaking(t, svc, subject)
	if back.OpponentID != top {
		t.Fatalf("after expiry OpponentID = %d, want %d (high-risk admitted again)", back.OpponentID, top)
	}
}

func TestRunBatch_ErrorIsolation(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject, _ := readyPair(t, database, aiUserID)
	svc := newMatchmakingService(t, database)

	outcomes, err := svc.RunBatch(context.Background(), []int{999999, subject}, matchmakingNow, 0)
	if err != nil {
		t.Fatalf("RunBatch: %v", err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("len(outcomes) = %d, want 2 (a per-boxer error must not abort the batch)", len(outcomes))
	}
	byID := map[int]Outcome{}
	for _, o := range outcomes {
		byID[o.BoxerID] = o
	}
	failed, ok := byID[999999]
	if !ok {
		t.Fatal("no outcome for the missing boxer 999999")
	}
	if failed.Reason != "error" {
		t.Fatalf("missing boxer Reason = %q, want error", failed.Reason)
	}
	good, ok := byID[subject]
	if !ok {
		t.Fatal("no outcome for the ready subject")
	}
	if good.OpponentID == 0 {
		t.Fatalf("subject OpponentID = 0 (reason %q), want a selection", good.Reason)
	}
}

// ============================================================================
// MAT-205: bounded rival bonus in candidate selection
// ============================================================================

// seedRivalry inserts a rivalry row directly (fixture state; the formation
// path is covered by the rivalry integration tests).
func seedRivalry(t *testing.T, database *sql.DB, a, b, intensity int) {
	t.Helper()
	rs := store.NewRivalryStore(database)
	ctx := context.Background()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck
	if err := rs.InsertTx(ctx, tx, a, b, intensity, time.Now()); err != nil {
		t.Fatalf("seed rivalry (%d,%d): %v", a, b, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

// TestRun_RivalBonusFlipsMarginalSelection pins the bounded bonus's whole
// purpose: a rival whose base utility is marginally LOWER than another
// candidate's is selected once the intensity-3 bonus (0.30) outweighs the gap.
// Fixture math: identical stats, so fit ties; the rival_challenge goal on X
// lifts its goal component by exactly 0.3*(1.0-0.5)=0.15 — strictly inside
// the bonus range, so base selection is X and the flip is deterministic.
func TestRun_RivalBonusFlipsMarginalSelection(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)

	subject := createAIBoxer(t, database, aiUserID, "MM RB Subject", 10, 0, 100)
	favored := createAIBoxer(t, database, aiUserID, "MM RB Favored", 10, 0, 100)
	rival := createAIBoxer(t, database, aiUserID, "MM RB Rival", 10, 0, 100)
	addPersona(t, database, subject, 50, 50)
	addPersona(t, database, favored, 50, 50)
	addPersona(t, database, rival, 50, 50)
	addGoal(t, database, subject, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	addGoal(t, database, subject, "rival_challenge", map[string]any{"boxer_id": favored})

	// Baseline (no rivalry): the goal-targeted candidate wins on base utility.
	baseSvc := newMatchmakingService(t, database)
	base := runMatchmaking(t, baseSvc, subject)
	if base.OpponentID != favored {
		t.Fatalf("baseline OpponentID = %d, want favored %d (fixture must start non-rival)", base.OpponentID, favored)
	}

	// Same fixtures, fresh DB semantics: rival seeded at max intensity flips it.
	seedRivalry(t, database, subject, rival, 3)
	flipSvc := newMatchmakingService(t, database)
	outcome := runMatchmaking(t, flipSvc, subject)
	if outcome.OpponentID != rival {
		t.Fatalf("OpponentID = %d, want rival %d (0.30 bonus must outweigh the 0.15 goal gap; favored=%d)",
			outcome.OpponentID, rival, favored)
	}
	row := lastDecision(t, database, subject)
	if row.Action != "select_opponent" || row.OpponentID != fmt.Sprintf("%d", rival) {
		t.Fatalf("decision = (%q, opponent %q), want (select_opponent, %d)", row.Action, row.OpponentID, rival)
	}
}

// TestRun_RivalNeverResurrectsUnavailableCandidate: the subject's rival has a
// scheduled upcoming fight, so availability gating (MAT-191) excludes it from
// candidate generation before scoring. Even at max intensity the bonus must
// not bring it back — rivalries are preferences, never gates.
func TestRun_RivalNeverResurrectsUnavailableCandidate(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)

	subject := createAIBoxer(t, database, aiUserID, "MM RG Subject", 10, 0, 100)
	rival := createAIBoxer(t, database, aiUserID, "MM RG Rival", 10, 0, 100)
	other := createAIBoxer(t, database, aiUserID, "MM RG Other", 10, 0, 100)
	addPersona(t, database, subject, 50, 50)
	addPersona(t, database, rival, 50, 50)
	addPersona(t, database, other, 50, 50)
	addGoal(t, database, subject, "rank_target", map[string]any{"criterion": "overall", "rank": 5})

	seedRivalry(t, database, subject, rival, 3)
	// The rival's only scheduled fight is with a third boxer far into the
	// future relative to matchmakingNow... but `addScheduledFight` books at
	// 2027-01-15, after matchmakingNow (2026-12-25), so the rival is
	// unavailable via the upcoming-fight gate.
	addScheduledFight(t, database, rival, createAIBoxer(t, database, aiUserID, "MM RG Placeholder", 10, 0, 100))

	svc := newMatchmakingService(t, database)
	outcome := runMatchmaking(t, svc, subject)
	if outcome.OpponentID == rival {
		t.Fatal("unavailable rival was selected despite the bonus — rivalries must never override availability")
	}
	row := lastDecision(t, database, subject)
	for _, c := range row.Candidates {
		if c.ID == rival {
			t.Fatalf("unavailable rival %d appears in logged candidates: %+v", rival, row.Candidates)
		}
	}
	if outcome.OpponentID != other {
		t.Fatalf("OpponentID = %d, want the available candidate %d", outcome.OpponentID, other)
	}
}

// TestRun_NoRivalryPathUnchanged: with no rivalry rows the bonus code path is
// inert — selection matches the pure engine and utilities stay in range.
func TestRun_NoRivalryPathUnchanged(t *testing.T) {
	t.Parallel()
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject, candidate := readyPair(t, database, aiUserID)

	svc := newMatchmakingService(t, database)
	outcome := runMatchmaking(t, svc, subject)
	if outcome.OpponentID != candidate {
		t.Fatalf("OpponentID = %d, want %d (single candidate, no rivalries)", outcome.OpponentID, candidate)
	}
	for _, u := range outcome.Utilities {
		if u > 1.0+1e-9 || u < 0 {
			t.Fatalf("utility %v outside [0,1] — without rivals the score must be untouched", u)
		}
	}
}
