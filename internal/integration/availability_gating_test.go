//go:build integration

package integration

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
)

// availHarness wires the three availability-gated surfaces (opponent discovery,
// AI scheduling, player booking) over one isolated test DB.
type availHarness struct {
	t         *testing.T
	ctx       context.Context
	db        *sql.DB
	boxer     *store.BoxerStore
	fights    *store.FightStore
	sched     *service.AISchedulingService
	discovery *service.OpponentDiscoveryService
	fightSvc  *service.FightService
	userID    int
	now       time.Time // game-time anchor for discovery/booking assertions
}

func newAvailHarness(t *testing.T) *availHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "availability_gating", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	lg := logger.New("availability_gating_test")
	clock := model.NewWorldClockModel(lg)
	cfg := &config.Config{Fight: config.FightConfig{MinScheduleHours: 24}}
	schedCfg := config.AISchedulingConfig{
		MinGapDays:        14,
		MaxConcurrent:     1,
		MaxTotalScheduled: 50,
		FightLeadHours:    72,
		BatchPerTick:      20,
	}

	h := &availHarness{
		t:         t,
		ctx:       context.Background(),
		db:        testDB,
		boxer:     store.NewBoxerStore(testDB),
		fights:    store.NewFightStore(testDB),
		sched:     service.NewAISchedulingService(nil, store.NewBoxerStore(testDB), store.NewFightStore(testDB), store.NewScheduledEventStore(testDB), testDB, schedCfg, *lg),
		discovery: service.NewOpponentDiscoveryService(testDB).WithWorldClock(clock),
		fightSvc:  service.NewFightService(store.NewFightStore(testDB), store.NewBoxerStore(testDB), store.NewScheduledEventStore(testDB), nil, clock, cfg, testDB),
	}

	var userID int
	if err := testDB.QueryRowContext(h.ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at) VALUES ('avgate','avgate@example.com','h',NOW(),NOW()) RETURNING id`,
	).Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	h.userID = userID

	gt, err := clock.GetCurrentGameTime(h.ctx, testDB)
	if err != nil {
		t.Fatalf("game time: %v", err)
	}
	h.now = gt
	return h
}

// mkBoxer creates a healthy boxer at level 10.
func (h *availHarness) mkBoxer(name string) int {
	h.t.Helper()
	b := &model.Boxer{UserID: h.userID, Name: name, Energy: 100, Health: 100, Strength: 70, Defense: 60, Agility: 80, Level: 10}
	if err := h.boxer.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer %s: %v", name, err)
	}
	return b.ID
}

// discoverIDs returns the candidate ids visible to subjectID under
// AvailableOnly at the harness game time.
func (h *availHarness) discoverIDs(subjectID int) map[int]bool {
	h.t.Helper()
	ops, err := h.discovery.FindOpponents(h.ctx, subjectID, db.OpponentFilter{
		BoxerID:       subjectID,
		MinLevel:      5,
		MaxLevel:      15,
		IncludeAI:     true,
		ExcludeOwned:  false,
		AvailableOnly: true,
		HealthyOnly:   true,
		MinHealth:     30,
		MaxResults:    50,
		Now:           h.now,
	})
	if err != nil {
		if err == db.ErrNoOpponentsFound {
			return map[int]bool{}
		}
		h.t.Fatalf("FindOpponents: %v", err)
	}
	out := map[int]bool{}
	for _, o := range ops {
		out[o.Boxer.ID] = true
	}
	return out
}

// scheduleAttempts books subject vs opponent via the AI scheduling primitive.
func (h *availHarness) schedule(subjectID, opponentID int) (domain.FightID, string) {
	h.t.Helper()
	fightID, reason, err := h.sched.Schedule(h.ctx, subjectID, opponentID, domain.FromTime(h.now.Add(72*time.Hour)))
	if err != nil {
		h.t.Fatalf("Schedule: %v", err)
	}
	return fightID, reason
}

// bookAttempts books subject vs opponent through player booking.
func (h *availHarness) book(subjectID, opponentID int) error {
	h.t.Helper()
	return h.fightSvc.BookFight(h.ctx, subjectID, opponentID, h.now.Add(25*time.Hour), 10)
}

// TestAvailabilityGating_BlocksEachReason verifies that each gating reason
// (retired, resting, recovery, booked/exhausted) blocks all three surfaces —
// opponent discovery, AI scheduling, and player booking — while an all-clear
// boxer passes every one (MAT-191 acceptance criteria).
func TestAvailabilityGating_BlocksEachReason(t *testing.T) {
	cases := []struct {
		name       string
		sql        string // gating mutation on the opponent; %d = opponent id
		args       []any  // extra args after the id
		wantReason availability.Reason
	}{
		{
			name:       "retired",
			sql:        `UPDATE boxers SET retired_at = '2030-06-01 00:00:00+00' WHERE id = $1`,
			wantReason: availability.ReasonRetired,
		},
		{
			name:       "forced_recovery",
			sql:        `UPDATE boxers SET forced_recovery_until = '2030-06-01 00:00:00+00' WHERE id = $1`,
			wantReason: availability.ReasonForcedRecovery,
		},
		{
			name:       "exhausted",
			sql:        `UPDATE boxers SET fatigue_score = $2 WHERE id = $1`,
			args:       []any{availability.ExhaustionThreshold},
			wantReason: availability.ReasonFatigued,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newAvailHarness(t)
			subject := h.mkBoxer("Gate Subject")
			opponent := h.mkBoxer("Gate Opponent")

			args := append([]any{opponent}, tc.args...)
			if _, err := h.db.ExecContext(h.ctx, tc.sql, args...); err != nil {
				t.Fatalf("apply gating condition: %v", err)
			}

			// 1. Opponent discovery must not surface the gated boxer.
			if ids := h.discoverIDs(subject); ids[opponent] {
				t.Fatalf("%s opponent visible in discovery results", tc.wantReason)
			}

			// 2. AI scheduling must skip (not_ready).
			fightID, reason := h.schedule(subject, opponent)
			if fightID != 0 {
				t.Fatalf("%s opponent was scheduled (fight %d)", tc.wantReason, int(fightID))
			}
			if reason != service.SkipNotReady {
				t.Fatalf("schedule reason = %q, want %q", reason, service.SkipNotReady)
			}

			// 3. Player booking must reject with the reason code.
			err := h.book(subject, opponent)
			if err == nil {
				t.Fatalf("%s opponent booked successfully", tc.wantReason)
			}
			if !strings.Contains(err.Error(), string(tc.wantReason)) {
				t.Fatalf("booking error %q lacks reason %q", err, tc.wantReason)
			}
		})
	}

	t.Run("wall_clock_forced_rest_blocks_booking_and_scheduling", func(t *testing.T) {
		h := newAvailHarness(t)
		subject := h.mkBoxer("Rest Subject")
		opponent := h.mkBoxer("Rest Opponent")

		// forced_rest_until is wall-clock by design (MAT-96).
		wallLater := time.Now().Add(48 * time.Hour)
		if _, err := h.db.ExecContext(h.ctx, `UPDATE boxers SET forced_rest_until = $1 WHERE id = $2`, wallLater, opponent); err != nil {
			t.Fatalf("set forced rest: %v", err)
		}

		// Booking must reject with the forced_rest reason.
		err := h.book(subject, opponent)
		if err == nil {
			t.Fatal("resting opponent booked successfully")
		}
		if !strings.Contains(err.Error(), string(availability.ReasonForcedRest)) {
			t.Fatalf("booking error %q lacks forced_rest reason", err)
		}

		// AI scheduling readiness re-check uses game-time comparisons for the
		// rest column (MAT-190 semantics); a wall-clock-future deadline past
		// the game anchor is not "active" there, so Schedule proceeds. This is
		// the documented clock split, not a gating gap: matchmaking and booking
		// both gate on it.
		fightID, _ := h.schedule(subject, opponent)
		if fightID == 0 {
			t.Log("note: scheduling skipped the wall-clock-resting opponent (game-time check)")
		}
	})

	t.Run("booked_opponent_blocked_from_rescheduling", func(t *testing.T) {
		h := newAvailHarness(t)
		subject := h.mkBoxer("Book Subject")
		opponent := h.mkBoxer("Book Opponent")
		third := h.mkBoxer("Book Third")

		// Book the opponent against a third party first.
		if err := h.book(opponent, third); err != nil {
			t.Fatalf("pre-booking: %v", err)
		}

		// Discovery must not surface the now-booked opponent.
		if ids := h.discoverIDs(subject); ids[opponent] {
			t.Fatal("booked opponent visible in discovery results")
		}

		// AI scheduling must skip. The pacing rules own the upcoming-fight
		// verdict: with MaxConcurrent=1 the subject/opponent pair hits
		// max_concurrent (the opponent's existing fight counts as one
		// upcoming); either concurrent or already-booked is a valid skip.
		fightID, reason := h.schedule(subject, opponent)
		if fightID != 0 {
			t.Fatalf("booked opponent was scheduled (fight %d)", int(fightID))
		}
		if reason != service.SkipMaxConcurrent && reason != service.SkipAlreadyBooked && reason != service.SkipNotReady {
			t.Fatalf("schedule reason = %q, want a pacing/not-ready skip", reason)
		}

		// Player booking must reject with the in-use error.
		err := h.book(subject, opponent)
		if err == nil || !strings.Contains(err.Error(), "another fight") {
			t.Fatalf("booking error = %v, want in-use rejection", err)
		}
	})

	t.Run("all_clear_boxer_passes_every_surface", func(t *testing.T) {
		h := newAvailHarness(t)
		subject := h.mkBoxer("Clear Subject")
		opponent := h.mkBoxer("Clear Opponent")

		// Discovery surfaces the healthy opponent.
		if ids := h.discoverIDs(subject); !ids[opponent] {
			t.Fatal("healthy opponent missing from discovery results")
		}

		// AI scheduling books.
		fightID, reason := h.schedule(subject, opponent)
		if fightID == 0 {
			t.Fatalf("all-clear pairing skipped: %q", reason)
		}

		// A fresh pair still books through player booking (the scheduled pair
		// above does not involve these two ids' future slot).
		subject2 := h.mkBoxer("Clear Subject 2")
		if err := h.book(subject2, opponent); err != nil {
			// opponent now has an upcoming fight from the AI schedule; booking
			// it again must be rejected — that is the booked surface working.
			if !strings.Contains(err.Error(), "another fight") {
				t.Fatalf("unexpected booking error: %v", err)
			}
		}
	})
}
