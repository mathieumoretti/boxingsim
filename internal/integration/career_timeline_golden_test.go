//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/service"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// TestCareerTimelineGolden is MAT-206's acceptance test: a fixed, scripted
// career (fixed IDs and timestamps — no wall-clock dependence in any
// assertion) must produce exactly the documented label sequence and summary
// values. rank_movement events are excluded from curation and contribute only
// to summary.PeakRank.
func TestCareerTimelineGolden(t *testing.T) {
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "career_golden", true)
	require.NotNil(t, testDB, "FreshDatabase returned nil - PostgreSQL not available")
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	ctx := context.Background()
	boxerStore := store.NewBoxerStore(testDB)
	fightStore := store.NewFightStore(testDB)
	wes := store.NewWorldEventStore(testDB)
	ps := store.NewPersonaStore(testDB)
	svc := service.NewCareerService(boxerStore, fightStore, wes, ps, testDB, nil, logger.New("career_golden_test"))

	newGoldBoxer := func(name string) int {
		var uid int
		require.NoError(t, testDB.QueryRowContext(ctx,
			`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
			 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
			 RETURNING id`).Scan(&uid))
		b := &model.Boxer{
			UserID: uid, Name: name, Health: 100, Energy: 100,
			Strength: 70, Defense: 60, Agility: 80, Level: 2, Age: 24,
		}
		require.NoError(t, boxerStore.Create(ctx, b))
		return b.ID
	}

	heroID := newGoldBoxer("GoldenHero")
	oppID := newGoldBoxer("CareerOpp")

	// Fixed fixture times — the entire script lives on one deterministic axis.
	base := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(hours int) time.Time { return base.Add(time.Duration(hours) * time.Hour) }

	// seedCompletedFight creates and completes a fight with an explicit end
	// time and data payload (the harness helper anchors at NOW; the golden
	// test must not).
	seedCompletedFight := func(id string, winnerID int, endTime time.Time, data map[string]any) {
		st := at(0)
		fid, err := fightStore.Create(ctx, domain.BoxerID(heroID), domain.BoxerID(oppID), &st, 12)
		require.NoError(t, err)
		_, err = testDB.ExecContext(ctx,
			`UPDATE fights SET status = 'completed', winner_id = $1, end_time = $2, data = $3::jsonb WHERE id = $4`,
			winnerID, endTime, mustJSON(t, data), int(fid))
		require.NoError(t, err)
	}
	seedEvent := func(e world.Event) {
		_, err := wes.Insert(ctx, e)
		require.NoError(t, err)
	}

	// The scripted career, oldest → newest:
	//  1. KO win over CareerOpp (hour 1)
	seedCompletedFight("win", heroID, at(1), map[string]any{"is_knockout": true, "method": "knockout"})
	//  2. first_win milestone (hour 2)
	seedEvent(world.Event{
		Type: world.EventCareerMilestone, Importance: world.ImportanceMajor,
		ActorID: heroID, Data: map[string]any{"kind": "first_win"}, OccurredAt: at(2),
	})
	//  3. goal achieved (hour 3)
	seedEvent(world.Event{
		Type: world.EventGoalAchieved, Importance: world.ImportanceMinor,
		ActorID: heroID, Data: map[string]any{"goal_type": "rank_target"}, OccurredAt: at(3),
	})
	//  4. rivalry formed with CareerOpp (hour 4) — actor=lo(5-style), target=hi
	seedEvent(world.Event{
		Type: world.EventRivalryFormed, Importance: world.ImportanceMajor,
		ActorID: heroID, TargetID: oppID, OccurredAt: at(4),
	})
	//  5. decision loss to CareerOpp (hour 5)
	seedCompletedFight("loss", oppID, at(5), map[string]any{"is_knockout": false})
	//  6. rank movements 10 → 7 → 3 (hours 6-7): excluded from labels; peak = 3
	seedEvent(world.Event{
		Type: world.EventRankMovement, Importance: world.ImportanceMinor,
		ActorID: heroID, Data: map[string]any{"pre_rank": 10.0, "post_rank": 7.0}, OccurredAt: at(6),
	})
	seedEvent(world.Event{
		Type: world.EventRankMovement, Importance: world.ImportanceMajor,
		ActorID: heroID, Data: map[string]any{"pre_rank": 7.0, "post_rank": 3.0}, OccurredAt: at(7),
	})
	//  7. retirement (hour 8)
	seedEvent(world.Event{
		Type: world.EventRetirement, Importance: world.ImportanceMajor,
		ActorID: heroID, Data: map[string]any{"rule": "age", "age": 34.0}, OccurredAt: at(8),
	})

	view, err := svc.TimelineView(ctx, heroID)
	require.NoError(t, err)
	require.NotNil(t, view)

	gotLabels := make([]string, 0, len(view.Items))
	for _, it := range view.Items {
		gotLabels = append(gotLabels, it.Label)
	}

	// Newest-first; rank_movement is EXCLUDED from curation, so the seeded
	// post_rank events contribute only to summary.PeakRank (== 3), never a label.
	want := []string{
		"Retired at age 34",             // retirement event (hour 8)
		"Lost by decision to CareerOpp", // completed loss fight (hour 5)
		"CareerOpp became a rival",      // rivalry_formed event (hour 4)
		"Achieved goal (rank_target)",   // goal_achieved event (hour 3)
		"First professional win",        // career_milestone first_win event (hour 2)
		"Knockout win vs CareerOpp",     // completed win fight (hour 1)
	}
	assert.Equal(t, want, gotLabels, "golden timeline label sequence")

	// Summary block against the fixture state.
	assert.Equal(t, 3, view.Summary.PeakRank)
	assert.Equal(t, 1, view.Summary.LongestStreak, "W then L: longest run is 1")
	require.NotNil(t, view.Summary.BestWin)
	assert.Equal(t, oppID, view.Summary.BestWin.OpponentID)
	assert.Equal(t, "CareerOpp", view.Summary.BestWin.OpponentName)
	require.NotNil(t, view.Summary.CareerSpan)
	// Compare instants: the DB round-trip may shift the location (UTC vs
	// local), not the moment.
	assert.True(t, at(1).Equal(view.Summary.CareerSpan.First), "span first = %v", view.Summary.CareerSpan.First)
	assert.True(t, at(8).Equal(view.Summary.CareerSpan.Last), "span last = %v", view.Summary.CareerSpan.Last)
	assert.False(t, view.Summary.Retired, "retirement event does not set the boxer row's retired_at")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
