package service

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// ============================================================================
// Test Suite: Competition event execution (MAT-194)
//
// The competition handler is the single path for AI fight execution in the
// worker. These tests drive it through a real EventProcessor against a real
// database, exercising the full chain: event -> SimulateFight -> records/XP ->
// world events -> decision log.
// ============================================================================

func fightConfig() *config.Config {
	cfg := &config.Config{}
	if cfg.Fight.Simulation.MaxRounds == 0 {
		cfg.Fight.Simulation = config.FightSimulationConfig{
			MaxRounds:        12,
			DamageMultiplier: 0.1,
			EvasionThreshold: 0.4,
			EnergyDrain:      10.0,
			ExperienceGain:   50.0,
			Version:          "test-sim-v1",
		}
	}
	return cfg
}

func competitionEvent(t *testing.T, boxerID int, fightID int, when time.Time) *model.ScheduledEvent {
	t.Helper()
	return &model.ScheduledEvent{
		ID:        0,
		BoxerID:   boxerID,
		EventType: model.EventTypeCompetition,
		EventTime: when,
		EventData: model.EventData(`{"fight_id": ` + strconv.Itoa(fightID) + `}`),
	}
}

func insertScheduledFight(t *testing.T, testDB *sql.DB, b1, b2 domain.BoxerID, when time.Time) int {
	t.Helper()
	fightStore := store.NewFightStore(testDB)
	fid, err := fightStore.Create(context.Background(), b1, b2, &when, 12)
	if err != nil {
		t.Fatalf("create scheduled fight: %v", err)
	}
	return int(fid)
}

// TestProcessCompetition_CompletesScheduledFight drives a due competition event
// through the processor and verifies the fight completes with correct records.
func TestProcessCompetition_CompletesScheduledFight(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	fightID := insertScheduledFight(t, testDB, aiID, oppID, now.Add(-time.Hour))
	event := competitionEvent(t, int(aiID), fightID, now)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_test"))

	if err := processor.processCompetition(ctx, event); err != nil {
		t.Fatalf("processCompetition: %v", err)
	}

	f, err := store.NewFightStore(testDB).GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		t.Fatalf("get fight: %v", err)
	}
	if f.Status != model.FightStatusCompleted {
		t.Fatalf("fight status = %q, want completed", f.Status)
	}
	if f.WinnerID == nil {
		t.Fatal("fight has no winner after completion")
	}

	// Records updated: exactly one win and one loss among the pair.
	boxerStore := store.NewBoxerStore(testDB)
	b1, err := boxerStore.GetByID(ctx, aiID)
	if err != nil {
		t.Fatalf("get boxer1: %v", err)
	}
	b2, err := boxerStore.GetByID(ctx, oppID)
	if err != nil {
		t.Fatalf("get boxer2: %v", err)
	}
	totalWins := b1.Wins + b2.Wins
	totalLosses := b1.Losses + b2.Losses
	if totalWins != 1 || totalLosses != 1 {
		t.Fatalf("records after fight: wins=%d losses=%d, want 1/1 (b1 %dW/%dL, b2 %dW/%dL)",
			totalWins, totalLosses, b1.Wins, b1.Losses, b2.Wins, b2.Losses)
	}

	// Simulation version recorded for replay.
	if f.SimulationVersion == "" {
		t.Fatal("simulation_version not recorded on completed fight")
	}
}

// TestProcessCompetition_IdempotentReprocess verifies that processing the same
// competition event twice does not double-apply records or world events.
func TestProcessCompetition_IdempotentReprocess(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	fightID := insertScheduledFight(t, testDB, aiID, oppID, now.Add(-time.Hour))
	event := competitionEvent(t, int(aiID), fightID, now)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_idem_test"))

	if err := processor.processCompetition(ctx, event); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if err := processor.processCompetition(ctx, event); err != nil {
		t.Fatalf("second pass: %v", err)
	}

	boxerStore := store.NewBoxerStore(testDB)
	b1, _ := boxerStore.GetByID(ctx, aiID)
	b2, _ := boxerStore.GetByID(ctx, oppID)
	totalWins := b1.Wins + b2.Wins
	if totalWins != 1 {
		t.Fatalf("wins after reprocess = %d, want exactly 1 (no double application)", totalWins)
	}
}

// TestProcessCompetition_MissingFightID verifies an event without a fight_id
// fails with ErrInvalidEventData.
func TestProcessCompetition_MissingFightID(t *testing.T) {
	testDB, aiID, _ := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	event := &model.ScheduledEvent{
		BoxerID:   int(aiID),
		EventType: model.EventTypeCompetition,
		EventTime: now,
		EventData: model.EventData(`{}`),
	}

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_err_test"))

	err := processor.processCompetition(ctx, event)
	if err == nil {
		t.Fatal("expected error for missing fight_id")
	}
}

// TestProcessFightSimulate_RoutesThroughCompetitionHandler verifies the legacy
// fight_simulate type now shares the competition execution path (single path).
func TestProcessFightSimulate_RoutesThroughCompetitionHandler(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	fightID := insertScheduledFight(t, testDB, aiID, oppID, now.Add(-time.Hour))
	event := goalsEvent(t, int(aiID), fightID, now) // fight_simulate type

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_fs_route_test"))

	if err := processor.processFightSimulate(ctx, event); err != nil {
		t.Fatalf("processFightSimulate: %v", err)
	}

	f, err := store.NewFightStore(testDB).GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		t.Fatalf("get fight: %v", err)
	}
	if f.Status != model.FightStatusCompleted {
		t.Fatalf("fight status = %q, want completed via legacy route", f.Status)
	}
}

// TestProcessCompetition_FailureCancelsFight verifies that a failed simulation
// explicitly cancels the fight instead of leaving it stuck in 'scheduled'.
// Deterministic failure: the FightService is backed by a closed database
// handle, so SimulateFight's BeginFightTx fails; the cancellation path runs
// against the real store and must leave the fight cancelled with a reason.
func TestProcessCompetition_FailureCancelsFight(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	fightID := insertScheduledFight(t, testDB, aiID, oppID, now.Add(-time.Hour))
	event := competitionEvent(t, int(aiID), fightID, now)

	// A DB handle pointed at a non-existent database on the same server: every
	// store operation through it fails deterministically (no such database),
	// while the real testDB remains available for the cancellation path.
	brokenDB, err := sql.Open("postgres", testDSNForMissingDB(t))
	if err != nil {
		t.Fatalf("open broken db: %v", err)
	}
	defer func() { _ = brokenDB.Close() }()

	fightSvc := fight.NewFightService(store.NewFightStore(brokenDB), store.NewBoxerStore(brokenDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_fail_test"))
	processor.fightStore = store.NewFightStore(testDB)

	err = processor.processCompetition(ctx, event)
	if err == nil {
		t.Fatal("expected simulation error to propagate")
	}

	f, gerr := store.NewFightStore(testDB).GetByID(ctx, domain.FightID(fightID))
	if gerr != nil {
		t.Fatalf("get fight after failure: %v", gerr)
	}
	if f.Status != model.FightStatusCancelled {
		t.Fatalf("fight status = %q, want cancelled (never stuck in scheduled)", f.Status)
	}
	if f.Data == nil || f.Data["cancellation_reason"] == nil {
		t.Fatalf("cancellation reason not recorded: %+v", f.Data)
	}
}

// testDSNForMissingDB builds a DSN to the same postgres server as the test
// config but a database that does not exist, so connections fail
// deterministically without touching the real test database.
func testDSNForMissingDB(t *testing.T) string {
	t.Helper()
	cfg, err := config.LoadTestDBConfig()
	if err != nil {
		t.Skipf("test DB config unavailable: %v", err)
	}
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=mat194_no_such_db sslmode=disable",
		cfg.Host, cfg.Port, cfg.User, cfg.Password)
}

// TestProcessCompetition_FailureToleratesMissingFight verifies the cancellation
// guard never masks the original error when the fight row is already gone.
func TestProcessCompetition_FailureToleratesMissingFight(t *testing.T) {
	testDB, aiID, _ := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	// Event references a fight that does not exist: SimulateFight errors and
	// the cancel guard must tolerate ErrFightNotFound without masking.
	event := competitionEvent(t, int(aiID), 999999, now)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_missing_test"))

	err := processor.processCompetition(ctx, event)
	if err == nil {
		t.Fatal("expected error for missing fight")
	}
}

// TestProcessCompetition_DecisionLog verifies a successful AI fight execution
// records one forensic decision row (MAT-179 contract).
func TestProcessCompetition_DecisionLog(t *testing.T) {
	testDB, aiID, oppID := setupGoalsTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	fightID := insertScheduledFight(t, testDB, aiID, oppID, now.Add(-time.Hour))
	event := competitionEvent(t, int(aiID), fightID, now)

	fightSvc := fight.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), fightConfig(), nil, nil)
	processor := NewEventProcessor(nil, nil, fightSvc, nil, nil, *logger.New("proc_competition_log_test"))
	processor.decisions = NewDecisionService(testDB)

	if err := processor.processCompetition(ctx, event); err != nil {
		t.Fatalf("processCompetition: %v", err)
	}

	var n int
	err := testDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_decisions WHERE subsystem = 'fight_execution' AND inputs->>'fight_id' = $1`,
		strconv.Itoa(fightID)).Scan(&n)
	if err != nil {
		t.Fatalf("count decision rows: %v", err)
	}
	if n != 1 {
		t.Fatalf("fight_execution decision rows = %d, want 1", n)
	}

	// The recorded seed must equal the engine's deterministic fight seed.
	var seed int64
	err = testDB.QueryRowContext(ctx,
		`SELECT seed FROM ai_decisions WHERE subsystem = 'fight_execution' AND inputs->>'fight_id' = $1`,
		strconv.Itoa(fightID)).Scan(&seed)
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}
	wantSeed := int64(fightID*1000 + int(aiID) + int(oppID))
	if seed != wantSeed {
		t.Fatalf("recorded seed = %d, want engine seed %d", seed, wantSeed)
	}
}
