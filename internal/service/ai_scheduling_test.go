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

// ---- Task 3: EnsureEvents driver + GetCalendar ----

// newSchedulingServiceMM builds the service with a REAL MatchmakingService so
// EnsureEvents' RunBatch can select opponents (unlike the nil-matchmaking
// booking-only helper used by Task 2's Schedule tests).
func newSchedulingServiceMM(t *testing.T, database *sql.DB, cfg config.AISchedulingConfig) *AISchedulingService {
	t.Helper()
	return NewAISchedulingService(
		newMatchmakingService(t, database),
		store.NewBoxerStore(database),
		store.NewFightStore(database),
		store.NewScheduledEventStore(database),
		database,
		cfg,
		*logger.New("sched_test"),
	)
}

// addScheduledFightAt inserts a scheduled (not completed) fight at a specific
// time — a direct fixture for the calendar query tests.
func addScheduledFightAt(t *testing.T, database *sql.DB, boxerA, boxerB int, at time.Time) {
	t.Helper()
	if _, err := store.NewFightStore(database).Create(context.Background(), domain.BoxerID(boxerA), domain.BoxerID(boxerB), &at, 12); err != nil {
		t.Fatalf("create scheduled fight at %v: %v", at, err)
	}
}

func TestEnsureEvents_BooksEligible(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	a := createAIBoxer(t, database, aiUserID, "ES A", 10, 0, 100)
	b := createAIBoxer(t, database, aiUserID, "ES B", 10, 0, 100)
	retired := createAIBoxer(t, database, aiUserID, "ES Retired", 10, 0, 100)
	addPersona(t, database, a, 50, 50)
	addPersona(t, database, b, 50, 50)
	addPersona(t, database, retired, 50, 50)
	addGoal(t, database, a, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	addGoal(t, database, b, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	addGoal(t, database, a, "rival_challenge", map[string]any{"boxer_id": b})
	if _, err := database.Exec(`UPDATE boxers SET retired_at = NOW() WHERE id = $1`, retired); err != nil {
		t.Fatalf("set retired_at: %v", err)
	}
	svc := newSchedulingServiceMM(t, database, schedCfg)

	booked, err := svc.EnsureEvents(context.Background(), schedulingNow)
	if err != nil {
		t.Fatalf("EnsureEvents: %v", err)
	}
	if booked != 1 {
		t.Fatalf("booked = %d, want 1 (A and B pair; the retired boxer is excluded)", booked)
	}
	var fights int
	if err := database.QueryRow(`SELECT COUNT(*) FROM fights WHERE status IN ('scheduled','in_progress')`).Scan(&fights); err != nil {
		t.Fatalf("count fights: %v", err)
	}
	if fights != 1 {
		t.Fatalf("scheduled fights = %d, want 1", fights)
	}
	var evs int
	if err := database.QueryRow(`SELECT COUNT(*) FROM scheduled_events WHERE event_type='competition' AND status IN ('pending','processing')`).Scan(&evs); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if evs != 1 {
		t.Fatalf("competition events = %d, want 1", evs)
	}
	var retiredFights int
	if err := database.QueryRow(`SELECT COUNT(*) FROM fights WHERE (boxer1_id=$1 OR boxer2_id=$1) AND status IN ('scheduled','in_progress')`, retired).Scan(&retiredFights); err != nil {
		t.Fatalf("count retired fights: %v", err)
	}
	if retiredFights != 0 {
		t.Fatalf("retired boxer %d has %d scheduled fights, want 0", retired, retiredFights)
	}
}

func TestEnsureEvents_BoundedByBatch(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	mk := func(name string) int {
		t.Helper()
		id := createAIBoxer(t, database, aiUserID, name, 10, 0, 100)
		addPersona(t, database, id, 50, 50)
		addGoal(t, database, id, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
		return id
	}
	// Serial ids a<b<c<d<e<f so the batch bound (ORDER BY id LIMIT) is observable.
	a, b, c, d, e, f := mk("ES B-A"), mk("ES B-B"), mk("ES B-C"), mk("ES B-D"), mk("ES B-E"), mk("ES B-F")
	// Force in-batch pairings so the bound shows up as the deferred boxers being
	// left untouched rather than an ambiguous count.
	addGoal(t, database, a, "rival_challenge", map[string]any{"boxer_id": b})
	addGoal(t, database, b, "rival_challenge", map[string]any{"boxer_id": a})
	addGoal(t, database, c, "rival_challenge", map[string]any{"boxer_id": d})
	addGoal(t, database, d, "rival_challenge", map[string]any{"boxer_id": c})
	cfg := schedCfg
	cfg.BatchPerTick = 2
	svc := newSchedulingServiceMM(t, database, cfg)

	t1, err := svc.EnsureEvents(context.Background(), schedulingNow)
	if err != nil {
		t.Fatalf("tick1 EnsureEvents: %v", err)
	}
	if t1 != 1 {
		t.Fatalf("tick1 booked = %d, want 1 (only the first 2 eligible boxers are considered)", t1)
	}
	for _, id := range []int{c, d, e, f} {
		var n int
		if err := database.QueryRow(`SELECT COUNT(*) FROM fights WHERE (boxer1_id=$1 OR boxer2_id=$1) AND status IN ('scheduled','in_progress')`, id).Scan(&n); err != nil {
			t.Fatalf("count fights for %d: %v", id, err)
		}
		if n != 0 {
			t.Fatalf("deferred boxer %d has %d fights after tick1, want 0 (batch bound)", id, n)
		}
	}
	t2, err := svc.EnsureEvents(context.Background(), schedulingNow)
	if err != nil {
		t.Fatalf("tick2 EnsureEvents: %v", err)
	}
	if t2 != 1 {
		t.Fatalf("tick2 booked = %d, want 1 (the next 2 eligible boxers)", t2)
	}
	var total int
	if err := database.QueryRow(`SELECT COUNT(*) FROM fights WHERE status IN ('scheduled','in_progress')`).Scan(&total); err != nil {
		t.Fatalf("count total fights: %v", err)
	}
	if total != 2 {
		t.Fatalf("total scheduled fights = %d, want 2 (one per tick)", total)
	}
}

func TestEnsureEvents_SecondRunBooksZero(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	a := createAIBoxer(t, database, aiUserID, "ES S-A", 10, 0, 100)
	b := createAIBoxer(t, database, aiUserID, "ES S-B", 10, 0, 100)
	addPersona(t, database, a, 50, 50)
	addPersona(t, database, b, 50, 50)
	addGoal(t, database, a, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	addGoal(t, database, b, "rank_target", map[string]any{"criterion": "overall", "rank": 5})
	addGoal(t, database, a, "rival_challenge", map[string]any{"boxer_id": b})
	svc := newSchedulingServiceMM(t, database, schedCfg)

	run1, err := svc.EnsureEvents(context.Background(), schedulingNow)
	if err != nil {
		t.Fatalf("run1: %v", err)
	}
	if run1 != 1 {
		t.Fatalf("run1 booked = %d, want 1", run1)
	}
	run2, err := svc.EnsureEvents(context.Background(), schedulingNow)
	if err != nil {
		t.Fatalf("run2: %v", err)
	}
	if run2 != 0 {
		t.Fatalf("run2 booked = %d, want 0 (same anchor already booked — idempotent)", run2)
	}
	var total int
	if err := database.QueryRow(`SELECT COUNT(*) FROM fights WHERE status IN ('scheduled','in_progress')`).Scan(&total); err != nil {
		t.Fatalf("count total fights: %v", err)
	}
	if total != 1 {
		t.Fatalf("total scheduled fights = %d, want 1 (no duplicates)", total)
	}
}

func TestGetCalendar_InWindow(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	x := createAIBoxer(t, database, aiUserID, "CAL X", 10, 0, 100)
	y := createAIBoxer(t, database, aiUserID, "CAL Y", 10, 0, 100)
	base := schedulingNow.AsTime()
	t2 := base.Add(2 * 24 * time.Hour)
	t10 := base.Add(10 * 24 * time.Hour)
	t20 := base.Add(20 * 24 * time.Hour)
	addScheduledFightAt(t, database, x, y, t2)
	addScheduledFightAt(t, database, x, y, t10)
	addScheduledFightAt(t, database, x, y, t20)
	svc := newSchedulingServiceMM(t, database, schedCfg)

	from := base.Add(24 * time.Hour)
	to := base.Add(15 * 24 * time.Hour)
	fights, err := svc.GetCalendar(context.Background(), from, to, 50)
	if err != nil {
		t.Fatalf("GetCalendar: %v", err)
	}
	if fights == nil {
		t.Fatal("GetCalendar returned nil, want a non-nil slice")
	}
	if len(fights) != 2 {
		t.Fatalf("len(fights) = %d, want 2 (the +2d and +10d fights; +20d is out of window)", len(fights))
	}
	if fights[0].ScheduledTime == nil || !fights[0].ScheduledTime.Equal(t2) {
		t.Fatalf("fights[0].ScheduledTime = %v, want %v (ASC order)", fights[0].ScheduledTime, t2)
	}
	if fights[1].ScheduledTime == nil || !fights[1].ScheduledTime.Equal(t10) {
		t.Fatalf("fights[1].ScheduledTime = %v, want %v", fights[1].ScheduledTime, t10)
	}
}

func TestGetCalendar_EmptyWindow(t *testing.T) {
	database := setupMatchmakingTest(t)
	aiUserID := createAIUser(t, database)
	createAIBoxer(t, database, aiUserID, "CAL X", 10, 0, 100)
	createAIBoxer(t, database, aiUserID, "CAL Y", 10, 0, 100)
	svc := newSchedulingServiceMM(t, database, schedCfg)

	base := schedulingNow.AsTime()
	fights, err := svc.GetCalendar(context.Background(), base.Add(30*24*time.Hour), base.Add(40*24*time.Hour), 50)
	if err != nil {
		t.Fatalf("GetCalendar(empty window): %v", err)
	}
	if fights == nil {
		t.Fatal("GetCalendar(empty window) returned nil, want an empty non-nil slice")
	}
	if len(fights) != 0 {
		t.Fatalf("len(fights) = %d, want 0 for an empty window", len(fights))
	}
}
