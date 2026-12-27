package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// fightAvailabilityFixture wires a FightService over a fresh database with one
// healthy subject/opponent pair and returns the booking helpers.
func fightAvailabilityFixture(t *testing.T) (*FightService, *store.FightStore, *sql.DB, context.Context, int, int, func() time.Time) {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "fight_avail", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	boxerStore := store.NewBoxerStore(testDB)
	fightStore := store.NewFightStore(testDB)
	eventStore := store.NewScheduledEventStore(testDB)
	lg := logger.New("test")
	worldClock := model.NewWorldClockModel(lg)
	cfg := &config.Config{Fight: config.FightConfig{MinScheduleHours: 24}}

	fightSvc := NewFightService(fightStore, boxerStore, eventStore, nil, worldClock, cfg, testDB)

	var userID int
	if err := testDB.QueryRowContext(ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at) VALUES ('faut','faut@example.com','h',NOW(),NOW()) RETURNING id`,
	).Scan(&userID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	newBoxer := func(name string) int {
		b := &model.Boxer{UserID: userID, Name: name, Energy: 100, Health: 100, Strength: 70, Defense: 60, Agility: 80, Level: 5}
		if err := boxerStore.Create(ctx, b); err != nil {
			t.Fatalf("create boxer %s: %v", name, err)
		}
		return b.ID
	}
	subject, opponent := newBoxer("AvSubject"), newBoxer("AvOpponent")

	gameTime := func() time.Time {
		gt, err := worldClock.GetCurrentGameTime(ctx, testDB)
		if err != nil {
			t.Fatalf("game time: %v", err)
		}
		return gt
	}
	return fightSvc, fightStore, testDB, ctx, subject, opponent, gameTime
}

// TestBookFight_AvailabilityGating verifies the shared availability predicate
// (MAT-191) gates fight booking: retired, resting, recovering, exhausted, and
// unhealthy boxers are rejected with reason-coded errors.
func TestBookFight_AvailabilityGating(t *testing.T) {
	cases := []struct {
		name       string
		mutate     string // SQL setting the gating condition on the subject
		wantReason availability.Reason
	}{
		// retired_at and forced_recovery_until are game-time columns (game time
		// starts 2030-01-01, so NOW()-based values would be long past);
		// forced_rest_until is checked against wall now at the booking gate
		// (MAT-96 clock split), so it gets a wall-clock deadline here.
		{"retired", `UPDATE boxers SET retired_at = '2030-06-01 00:00:00+00' WHERE id = $1`, availability.ReasonRetired},
		{"forced_rest", `UPDATE boxers SET forced_rest_until = $2 WHERE id = $1`, availability.ReasonForcedRest},
		{"forced_recovery", `UPDATE boxers SET forced_recovery_until = '2030-06-01 00:00:00+00' WHERE id = $1`, availability.ReasonForcedRecovery},
		{"fatigued", `UPDATE boxers SET fatigue_score = $2 WHERE id = $1`, availability.ReasonFatigued},
		{"unhealthy", `UPDATE boxers SET health = $2 WHERE id = $1`, availability.ReasonUnhealthy},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fightSvc, fightStore, testDB, ctx, subject, opponent, gameTime := fightAvailabilityFixture(t)
			args := []any{subject}
			switch tc.wantReason {
			case availability.ReasonForcedRest:
				args = append(args, time.Now().Add(48*time.Hour)) // wall-clock column (MAT-96)
			case availability.ReasonFatigued:
				args = append(args, availability.ExhaustionThreshold)
			case availability.ReasonUnhealthy:
				args = append(args, availability.MinHealthThreshold-1)
			}
			if _, err := testDB.ExecContext(ctx, tc.mutate, args...); err != nil {
				t.Fatalf("apply gating condition: %v", err)
			}

			scheduled := gameTime().Add(25 * time.Hour)
			err := fightSvc.BookFight(ctx, subject, opponent, scheduled, 10)
			if err == nil {
				t.Fatalf("BookFight succeeded but boxer is %s", tc.wantReason)
			}
			if !strings.Contains(err.Error(), string(tc.wantReason)) {
				t.Fatalf("error %q does not carry reason code %q", err, tc.wantReason)
			}
			fights, ferr := fightStore.GetByBoxer(ctx, domain.BoxerID(subject), 10)
			if ferr != nil {
				t.Fatalf("list fights: %v", ferr)
			}
			for _, f := range fights {
				if f.Status == model.FightStatusScheduled {
					t.Fatalf("a scheduled fight exists despite %s rejection", tc.wantReason)
				}
			}
		})
	}
}

// TestBookFight_HealthyPairBooks verifies the gating does not break normal
// booking (the happy path still works end to end).
func TestBookFight_HealthyPairBooks(t *testing.T) {
	fightSvc, fightStore, _, ctx, subject, opponent, gameTime := fightAvailabilityFixture(t)
	scheduled := gameTime().Add(25 * time.Hour)
	if err := fightSvc.BookFight(ctx, subject, opponent, scheduled, 10); err != nil {
		t.Fatalf("BookFight failed for healthy pair: %v", err)
	}
	fights, err := fightStore.GetByBoxer(ctx, domain.BoxerID(subject), 10)
	if err != nil {
		t.Fatalf("list fights: %v", err)
	}
	if len(fights) == 0 || fights[0].Status != model.FightStatusScheduled {
		t.Fatalf("expected one scheduled fight, got %+v", fights)
	}
}

// TestBookFight_UpcomingFightRejected verifies a boxer with an existing
// scheduled fight is rejected via the upcoming-fight signal.
func TestBookFight_UpcomingFightRejected(t *testing.T) {
	fightSvc, _, testDB, ctx, subject, opponent, gameTime := fightAvailabilityFixture(t)

	var userID int
	if err := testDB.QueryRowContext(ctx, `SELECT user_id FROM boxers WHERE id = $1`, subject).Scan(&userID); err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	third := &model.Boxer{UserID: userID, Name: "AvThird", Energy: 100, Health: 100, Strength: 70, Defense: 60, Agility: 80, Level: 5}
	if err := store.NewBoxerStore(testDB).Create(ctx, third); err != nil {
		t.Fatalf("create third boxer: %v", err)
	}
	first := gameTime().Add(25 * time.Hour)
	if err := fightSvc.BookFight(ctx, subject, third.ID, first, 10); err != nil {
		t.Fatalf("first booking failed: %v", err)
	}

	// Second booking for the same subject must be rejected as in-use/upcoming.
	second := gameTime().Add(50 * time.Hour)
	err := fightSvc.BookFight(ctx, subject, opponent, second, 10)
	if err == nil {
		t.Fatal("second booking succeeded despite scheduled fight")
	}
	if !errors.Is(err, store.ErrBoxerInUse) && !strings.Contains(err.Error(), "another fight") {
		t.Fatalf("error %q lacks upcoming-fight signal", err)
	}
}
