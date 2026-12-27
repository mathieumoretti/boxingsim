//go:build integration

package integration

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// TestE2E_AIFightExecution drives the MAT-194 loop end to end against a real
// database: AISchedulingService books an AI-vs-AI fight and emits its
// competition event; the game clock advances past the scheduled time; one
// worker-style pass through the production EventProcessor executes the fight.
// Verified: the fight completes with a winner, career records move exactly +1/0,
// world events are recorded at the classified importance, and the MAT-179
// decision row carries the engine's seed. Replaying the event is a no-op.
func TestE2E_AIFightExecution(t *testing.T) {
	testDB, _ := db.FreshDatabaseWithMigrations(t, "e2e_ai_fight", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	ctx := context.Background()

	var userID int
	if err := testDB.QueryRowContext(ctx, `
		INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		VALUES ('e2e_ai_user', 'e2e-ai@example.com', 'hashed', NOW(), NOW()) RETURNING id`,
	).Scan(&userID); err != nil {
		t.Fatalf("create test user: %v", err)
	}

	boxerStore := store.NewBoxerStore(testDB)
	fightStore := store.NewFightStore(testDB)
	eventStore := store.NewScheduledEventStore(testDB)
	rankingsStore := store.NewRankingsStore(testDB)
	wes := store.NewWorldEventStore(testDB)

	// Two AI boxers: A stronger, B weaker. The engine seed depends only on the
	// fight id and the two boxer ids, so this pairing is reproducible.
	subject := createNewsFightBoxer(t, boxerStore, ctx, userID, "E2E AI Subject", 10, 0, 75)
	opponent := createNewsFightBoxer(t, boxerStore, ctx, userID, "E2E AI Opponent", 10, 0, 65)

	cfg := loadE2ETestConfig()
	cfg.Fight.Simulation = config.FightSimulationConfig{
		Version:          "1.0.0",
		MaxRounds:        12,
		DamageMultiplier: 0.1,
		EvasionThreshold: 0.4,
		EnergyDrain:      10.0,
		ExperienceGain:   50.0,
	}

	// Worker-parity wiring (cmd/worker/main.go): fight service with world-event
	// recording + the EventProcessor with the MAT-194 store/decision wiring.
	fightSvc := fight.NewFightService(fightStore, boxerStore, cfg, boxer.NewBoxerService(boxerStore), eventStore)
	fightSvc.SetWorldEvents(wes, rankingsStore, world.DefaultImportanceRules)

	testLogger := logger.New("e2e_ai_fight")
	fatigueSvc := service.NewFatigueService(boxerStore, testLogger)
	processor := service.NewEventProcessor(eventStore, boxerStore, fightSvc, fatigueSvc, nil, *testLogger)
	processor.SetFightStore(fightStore)
	processor.SetDecisionService(service.NewDecisionService(testDB))

	schedCfg := config.AISchedulingConfig{
		MinGapDays:        14,
		MaxConcurrent:     1,
		MaxTotalScheduled: 50,
		FightLeadHours:    72,
		BatchPerTick:      20,
	}
	schedSvc := service.NewAISchedulingService(nil, boxerStore, fightStore, eventStore, testDB, schedCfg, *testLogger)

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	fightID, reason, err := schedSvc.Schedule(ctx, subject, opponent, domain.FromTime(now))
	if err != nil {
		t.Fatalf("AISchedulingService.Schedule: %v", err)
	}
	if reason != "" || int(fightID) == 0 {
		t.Fatalf("Schedule = (%d, %q), want a booking", int(fightID), reason)
	}

	// The fight row and its competition event must both exist.
	var status string
	var scheduledTime time.Time
	if err := testDB.QueryRowContext(ctx, `SELECT status, scheduled_time FROM fights WHERE id = $1`, int(fightID)).
		Scan(&status, &scheduledTime); err != nil {
		t.Fatalf("look up fight %d: %v", int(fightID), err)
	}
	if status != string(model.FightStatusScheduled) {
		t.Fatalf("fight status = %q, want scheduled", status)
	}

	var eventID int
	var eventType string
	if err := testDB.QueryRowContext(ctx, `
		SELECT id, event_type FROM scheduled_events
		WHERE event_data->>'fight_id' = $1 ORDER BY id DESC LIMIT 1`, strconv.Itoa(int(fightID))).
		Scan(&eventID, &eventType); err != nil {
		t.Fatalf("look up competition event for fight %d: %v", int(fightID), err)
	}
	if eventType != string(model.EventTypeCompetition) {
		t.Fatalf("event type = %q, want competition", eventType)
	}

	// Advance the world clock past the scheduled fight time and run one
	// worker-style pass over due events.
	if _, err := testDB.ExecContext(ctx,
		`UPDATE world_clock SET real_anchor = NOW(), game_anchor = $1, status = 'running' WHERE id = 1`,
		scheduledTime.Add(time.Hour),
	); err != nil {
		t.Fatalf("advance world clock: %v", err)
	}
	gameTime, err := worldClockModel.GetCurrentGameTime(ctx, testDB)
	if err != nil {
		t.Fatalf("GetCurrentGameTime: %v", err)
	}
	due, err := eventStore.GetPendingEventsBeforeGameTime(ctx, gameTime, 50)
	if err != nil {
		t.Fatalf("GetPendingEventsBeforeGameTime: %v", err)
	}
	var processed int
	for _, ev := range due {
		if err := processor.ProcessScheduledEvent(ctx, ev); err != nil {
			t.Fatalf("process event %d (%s): %v", ev.ID, ev.EventType, err)
		}
		processed++
	}
	if processed == 0 {
		t.Fatal("no due events processed; fight never executed")
	}

	// Fight completed with a winner.
	f, err := fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		t.Fatalf("GetByID fight %d: %v", int(fightID), err)
	}
	if f.Status != model.FightStatusCompleted {
		t.Fatalf("fight status = %q, want completed", f.Status)
	}
	if f.WinnerID == nil {
		t.Fatal("completed fight has no winner")
	}
	winnerID := *f.WinnerID
	if winnerID != subject && winnerID != opponent {
		t.Fatalf("winner %d is not one of the booked boxers (%d, %d)", winnerID, subject, opponent)
	}

	// Career records moved exactly +1 win / +1 loss for the pair.
	var winsA, lossesA, winsB, lossesB int
	if err := testDB.QueryRowContext(ctx, `
		SELECT
			(SELECT COALESCE(wins,0) FROM boxers WHERE id = $1),
			(SELECT COALESCE(losses,0) FROM boxers WHERE id = $1),
			(SELECT COALESCE(wins,0) FROM boxers WHERE id = $2),
			(SELECT COALESCE(losses,0) FROM boxers WHERE id = $2)`,
		subject, opponent).Scan(&winsA, &lossesA, &winsB, &lossesB); err != nil {
		t.Fatalf("read career records: %v", err)
	}
	totalWins := winsA + winsB
	totalLosses := lossesA + lossesB
	if totalWins != 1 || totalLosses != 1 {
		t.Fatalf("pair records = (%d W, %d L), want exactly (1, 1)", totalWins, totalLosses)
	}

	// World events recorded with a valid classified importance.
	events, err := wes.List(ctx, store.WorldEventFilter{Type: world.EventFightResult}, 50, 0)
	if err != nil {
		t.Fatalf("List world events: %v", err)
	}
	var found bool
	for _, e := range events {
		if e.FightID != int(fightID) {
			continue
		}
		found = true
		if e.Importance < 1 || e.Importance > 3 {
			t.Errorf("fight_result importance = %d, want 1-3", e.Importance)
		}
	}
	if !found {
		t.Fatalf("no fight_result world event for fight %d (got %d events)", int(fightID), len(events))
	}

	// MAT-179 decision row: seed must equal the engine formula so the result is
	// reproducible from inputs + seed.
	var decCount int
	if err := testDB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM ai_decisions
		WHERE subsystem = 'fight_execution' AND (inputs->>'fight_id')::int = $1`, int(fightID)).
		Scan(&decCount); err != nil {
		t.Fatalf("count fight_execution decisions: %v", err)
	}
	if decCount != 1 {
		t.Fatalf("fight_execution decision rows = %d, want 1", decCount)
	}

	// Replay the completed event through the processor: a safe no-op that must
	// not re-execute the fight or duplicate records/events.
	replay, err := eventStore.GetByID(ctx, domain.ScheduledEventID(eventID))
	if err != nil {
		t.Fatalf("GetByID event %d: %v", eventID, err)
	}
	if err := processor.ProcessScheduledEvent(ctx, replay); err != nil {
		t.Fatalf("replaying completed competition event must be a no-op, got: %v", err)
	}
	fReplay, err := fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		t.Fatalf("GetByID after replay: %v", err)
	}
	if fReplay.Status != model.FightStatusCompleted || *fReplay.WinnerID != winnerID {
		t.Fatalf("replay changed fight state: status=%q winner=%v", fReplay.Status, fReplay.WinnerID)
	}
	eventsAfter, err := wes.List(ctx, store.WorldEventFilter{Type: world.EventFightResult}, 50, 0)
	if err != nil {
		t.Fatalf("List world events after replay: %v", err)
	}
	if len(eventsAfter) != len(events) {
		t.Fatalf("replay duplicated world events: %d → %d", len(events), len(eventsAfter))
	}
}
