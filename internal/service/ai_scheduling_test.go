package service

import (
	"context"
	"database/sql"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

var (
	pacingScheduled = time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	// 20 days before the proposal — comfortably past a 14-day min gap.
	pacingOldFight = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
)

// basePacing is an all-green input: prior fights 20d out, nobody upcoming,
// total far below the cap.
var basePacing = PacingInput{
	MinGapDays:        14,
	MaxConcurrent:     1,
	MaxTotalScheduled: 50,
	ScheduledTime:     pacingScheduled,
	SubjectLastFight:  pacingOldFight,
	OpponentLastFight: pacingOldFight,
}

func assertPacing(t *testing.T, in PacingInput, wantOK bool, wantReason string) {
	t.Helper()
	ok, reason := PacingDecision(in)
	if ok != wantOK || reason != wantReason {
		t.Fatalf("PacingDecision = (%v, %q), want (%v, %q)", ok, reason, wantOK, wantReason)
	}
}

func TestPacingDecision_Ok(t *testing.T) {
	in := basePacing
	assertPacing(t, in, true, "")
}

func TestPacingDecision_MarginBoundary(t *testing.T) {
	// Exactly MinGapDays (14) before the proposal is allowed (>=, not >).
	exact := basePacing
	exact.SubjectLastFight = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC) // 14d before Dec 26
	assertPacing(t, exact, true, "")

	// One day short (13d) is a skip.
	under := basePacing
	under.SubjectLastFight = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) // 13d before Dec 26
	assertPacing(t, under, false, "min_gap")
}

func TestPacingDecision_SubjectMinGap(t *testing.T) {
	in := basePacing
	in.SubjectLastFight = pacingScheduled.Add(-3 * 24 * time.Hour)
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_OpponentMinGap(t *testing.T) {
	in := basePacing
	in.OpponentLastFight = pacingScheduled.Add(-3 * 24 * time.Hour)
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_MaxConcurrent(t *testing.T) {
	subject := basePacing
	subject.SubjectUpcoming = basePacing.MaxConcurrent
	assertPacing(t, subject, false, "max_concurrent")

	opponent := basePacing
	opponent.OpponentUpcoming = basePacing.MaxConcurrent
	assertPacing(t, opponent, false, "max_concurrent")
}

func TestPacingDecision_Cap(t *testing.T) {
	in := basePacing
	in.TotalScheduled = basePacing.MaxTotalScheduled
	assertPacing(t, in, false, "cap_reached")
}

func TestPacingDecision_Orderness(t *testing.T) {
	// All three violated → min_gap wins (checked first).
	in := basePacing
	in.SubjectLastFight = pacingScheduled.Add(-1 * 24 * time.Hour)
	in.SubjectUpcoming = basePacing.MaxConcurrent
	in.TotalScheduled = basePacing.MaxTotalScheduled
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_NoPriorFight(t *testing.T) {
	in := basePacing
	in.SubjectLastFight = time.Time{}
	in.OpponentLastFight = time.Time{}
	assertPacing(t, in, true, "")
}

// ---- Task 2: AISchedulingService.Schedule (atomic booking primitive) ----

var (
	schedulingNow = domain.FromTime(time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC))
	// schedCfg mirrors config defaults: 14d min gap, 1 concurrent, cap 50,
	// fights scheduled 72h out.
	schedCfg = config.AISchedulingConfig{
		MinGapDays:        14,
		MaxConcurrent:     1,
		MaxTotalScheduled: 50,
		FightLeadHours:    72,
		BatchPerTick:      20,
	}
)

func newSchedulingService(t *testing.T, database *sql.DB, cfg config.AISchedulingConfig) *AISchedulingService {
	t.Helper()
	// matchmaking is unused by Schedule; a nil is a safe stand-in.
	return NewAISchedulingService(
		nil,
		store.NewBoxerStore(database),
		store.NewFightStore(database),
		store.NewScheduledEventStore(database),
		database,
		cfg,
		*logger.New("sched_test"),
	)
}

// addCompletedFight inserts a non-cancelled, completed fight in the past (it is
// the "last fight" for the min-gap rule but not an upcoming fight).
func addCompletedFight(t *testing.T, database *sql.DB, boxerA, boxerB int, at time.Time) {
	t.Helper()
	id, err := store.NewFightStore(database).Create(context.Background(), domain.BoxerID(boxerA), domain.BoxerID(boxerB), &at, 12)
	if err != nil {
		t.Fatalf("create completed fight: %v", err)
	}
	if _, err := database.Exec(`UPDATE fights SET status = 'completed' WHERE id = $1`, int(id)); err != nil {
		t.Fatalf("set completed status: %v", err)
	}
}

func TestSchedule_HappyPath(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
	opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
	svc := newSchedulingService(t, database, schedCfg)

	fightID, reason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if reason != "" {
		t.Fatalf("reason = %q, want empty (success)", reason)
	}
	if int(fightID) <= 0 {
		t.Fatalf("fightID = %d, want > 0", int(fightID))
	}

	wantTime := schedulingNow.AsTime().Add(72 * time.Hour)
	var (
		status string
		fTime  time.Time
		round  int
		boxer1 int
		boxer2 int
	)
	if err := database.QueryRow(`
		SELECT status, scheduled_time, round, boxer1_id, boxer2_id
		FROM fights WHERE id = $1`, int(fightID)).
		Scan(&status, &fTime, &round, &boxer1, &boxer2); err != nil {
		t.Fatalf("no fight row for id %d: %v", int(fightID), err)
	}
	if status != "scheduled" {
		t.Fatalf("status = %q, want scheduled", status)
	}
	if !fTime.Equal(wantTime) {
		t.Fatalf("scheduled_time = %v, want %v", fTime, wantTime)
	}
	if round != 12 {
		t.Fatalf("round = %d, want 12", round)
	}
	if !(boxer1 == subject && boxer2 == opponent) && !(boxer1 == opponent && boxer2 == subject) {
		t.Fatalf("fighters = [%d, %d], want %d and %d", boxer1, boxer2, subject, opponent)
	}

	var evType string
	var evTime time.Time
	var evFightID sql.NullString
	if err := database.QueryRow(`
		SELECT event_type, event_time, event_data->>'fight_id'
		FROM scheduled_events
		WHERE boxer_id = $1 AND event_type = 'competition'
		ORDER BY id DESC LIMIT 1`, subject).
		Scan(&evType, &evTime, &evFightID); err != nil {
		t.Fatalf("no competition event for subject %d: %v", subject, err)
	}
	if evType != "competition" {
		t.Fatalf("event_type = %q, want competition", evType)
	}
	if !evTime.Equal(wantTime) {
		t.Fatalf("event_time = %v, want %v", evTime, wantTime)
	}
	if !evFightID.Valid || evFightID.String != fmtInt(int(fightID)) {
		t.Fatalf("event_data->>fight_id = %q, want %d", evFightID.String, int(fightID))
	}
}

func TestSchedule_NotReadySkips(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, database *sql.DB, id int)
	}{
		{
			name: "opponent_retired",
			mutate: func(t *testing.T, database *sql.DB, id int) {
				if _, err := database.Exec(`UPDATE boxers SET retired_at = NOW() WHERE id = $1`, id); err != nil {
					t.Fatalf("set retired_at: %v", err)
				}
			},
		},
		{
			name: "opponent_missing",
			// no mutation: the opponent id passed to Schedule does not exist.
			mutate: func(t *testing.T, database *sql.DB, id int) {},
		},
		{
			name: "opponent_forced_rest",
			mutate: func(t *testing.T, database *sql.DB, id int) {
				later := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
				setBoxer(t, database, id, func(b *model.Boxer) { b.ForcedRestUntil = &later })
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database := setupMatchmakingTest(t)
			aiUserID := createAIUser(t, database)
			subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
			opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
			tc.mutate(t, database, opponent)
			svc := newSchedulingService(t, database, schedCfg)

			opID := opponent
			if tc.name == "opponent_missing" {
				opID = 999999 // no such boxer
			}
			fightID, reason, err := svc.Schedule(context.Background(), subject, opID, schedulingNow)
			if err != nil {
				t.Fatalf("Schedule: %v", err)
			}
			if int(fightID) != 0 {
				t.Fatalf("fightID = %d, want 0 (skip)", int(fightID))
			}
			if reason != SkipNotReady {
				t.Fatalf("reason = %q, want %q", reason, SkipNotReady)
			}
		})
	}
}

func TestSchedule_MinGapSkips(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
	opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
	other := createAIBoxer(t, database, aiUserID, "SCH Other", 10, 0, 100)
	// Subject fought 3 days ago → within the 14-day min gap (a completed fight
	// so it does not also trip the max-concurrent rule).
	addCompletedFight(t, database, subject, other, schedulingNow.AsTime().Add(-3*24*time.Hour))
	svc := newSchedulingService(t, database, schedCfg)

	fightID, reason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if int(fightID) != 0 {
		t.Fatalf("fightID = %d, want 0 (skip)", int(fightID))
	}
	if reason != SkipMinGap {
		t.Fatalf("reason = %q, want %q", reason, SkipMinGap)
	}
}

func TestSchedule_MaxConcurrentSkips(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
	opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
	other := createAIBoxer(t, database, aiUserID, "SCH Other", 10, 0, 100)
	// Subject already has a scheduled fight (with another boxer) → 1 concurrent.
	addScheduledFight(t, database, subject, other)
	svc := newSchedulingService(t, database, schedCfg)

	fightID, reason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if int(fightID) != 0 {
		t.Fatalf("fightID = %d, want 0 (skip)", int(fightID))
	}
	if reason != SkipMaxConcurrent {
		t.Fatalf("reason = %q, want %q", reason, SkipMaxConcurrent)
	}
}

func TestSchedule_CapSkips(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
	opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
	capA := createAIBoxer(t, database, aiUserID, "SCH CapA", 10, 0, 100)
	capB := createAIBoxer(t, database, aiUserID, "SCH CapB", 10, 0, 100)
	// One scheduled fight already exists world-wide; the cap is 1.
	addScheduledFight(t, database, capA, capB)
	cfg := schedCfg
	cfg.MaxTotalScheduled = 1
	svc := newSchedulingService(t, database, cfg)

	fightID, reason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if int(fightID) != 0 {
		t.Fatalf("fightID = %d, want 0 (skip)", int(fightID))
	}
	if reason != SkipCapReached {
		t.Fatalf("reason = %q, want %q", reason, SkipCapReached)
	}
}

func TestSchedule_IdempotentSameAnchor(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	subject := createAIBoxer(t, database, aiUserID, "SCH Subject", 10, 0, 100)
	opponent := createAIBoxer(t, database, aiUserID, "SCH Opponent", 10, 0, 100)
	svc := newSchedulingService(t, database, schedCfg)

	firstID, firstReason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil || firstReason != "" || int(firstID) == 0 {
		t.Fatalf("first Schedule = (%d, %q, %v), want a booking", int(firstID), firstReason, err)
	}

	secondID, secondReason, err := svc.Schedule(context.Background(), subject, opponent, schedulingNow)
	if err != nil {
		t.Fatalf("second Schedule error: %v", err)
	}
	if int(secondID) != 0 {
		t.Fatalf("second fightID = %d, want 0 (idempotent skip)", int(secondID))
	}
	if secondReason != SkipAlreadyBooked && secondReason != SkipMaxConcurrent {
		t.Fatalf("second reason = %q, want %q or %q", secondReason, SkipAlreadyBooked, SkipMaxConcurrent)
	}

	var fights int
	if err := database.QueryRow(`
		SELECT COUNT(*) FROM fights
		WHERE (boxer1_id = $1 AND boxer2_id = $2) OR (boxer1_id = $2 AND boxer2_id = $1)
		AND status IN ('scheduled','in_progress')`, subject, opponent).Scan(&fights); err != nil {
		t.Fatalf("count pair fights: %v", err)
	}
	if fights != 1 {
		t.Fatalf("scheduled fights for the pair = %d, want exactly 1", fights)
	}
}

func TestSchedule_ConcurrentSharedBoxer(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	sub := createAIBoxer(t, database, aiUserID, "SCH Sub", 10, 0, 100)
	opA := createAIBoxer(t, database, aiUserID, "SCH OpA", 10, 0, 100)
	opB := createAIBoxer(t, database, aiUserID, "SCH OpB", 10, 0, 100)
	svc := newSchedulingService(t, database, schedCfg)

	// The guard (per-boxer advisory lock + check-then-insert) must keep the
	// shared boxer to AT MOST one concurrent booking and leave no orphan
	// competition event, no matter how the goroutines interleave. The durable
	// DB state is the invariant we assert: a goroutine that loses to a
	// transient network error simply rolls back (leaving no partial state), so
	// the count of committed fights is still <= 1. Liveness (a booking CAN
	// succeed) is pinned separately by TestSchedule_HappyPath.
	const perSide = 2
	var wg sync.WaitGroup
	start := make(chan struct{})
	var mu sync.Mutex
	errs := 0
	run := func(opp int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// Bounded context: if a goroutine's connection dies or its
			// transaction hangs behind a reaped backend, the abort releases its
			// lock and lets the queue drain instead of stalling the test.
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, _, err := svc.Schedule(ctx, sub, opp, schedulingNow); err != nil {
				mu.Lock()
				errs++
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < perSide; i++ {
		run(opA)
	}
	for i := 0; i < perSide; i++ {
		run(opB)
	}
	close(start)
	wg.Wait()
	if errs > 0 {
		t.Logf("%d/%d concurrent bookings hit an error; asserting the durable invariant anyway", errs, 2*perSide)
	}

	var fights int
	if err := database.QueryRow(`
		SELECT COUNT(*) FROM fights
		WHERE (boxer1_id = $1 OR boxer2_id = $1) AND status IN ('scheduled','in_progress')`, sub).
		Scan(&fights); err != nil {
		t.Fatalf("count subject fights: %v", err)
	}
	if fights > 1 {
		t.Fatalf("subject %d has %d concurrent scheduled fights, want at most 1 (the guard must serialize bookings)", sub, fights)
	}
	var orphans int
	if err := database.QueryRow(`
		SELECT COUNT(*) FROM scheduled_events e
		WHERE e.event_type = 'competition'
		AND NOT EXISTS (SELECT 1 FROM fights f WHERE f.id = (e.event_data->>'fight_id')::int)`).
		Scan(&orphans); err != nil {
		t.Fatalf("count orphan events: %v", err)
	}
	if orphans != 0 {
		t.Fatalf("orphan competition events = %d, want 0 (a booking is fight+event, atomically)", orphans)
	}
}

// fmtInt is a tiny fmt.Sprintf("%d", ...) stand-off to keep this test file's
// import surface small.
func fmtInt(v int) string {
	return strconv.Itoa(v)
}
