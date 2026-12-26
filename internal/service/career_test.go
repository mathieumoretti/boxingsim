package service

import (
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptTime(v time.Time) *time.Time { return &v }
func pint(v int) *int               { return &v }

func completedFight(id, myID, opp int, at time.Time, winner *int) model.Fight {
	return model.Fight{
		ID:       id,
		Boxer1ID: myID,
		Boxer2ID: opp,
		Status:   model.FightStatusCompleted,
		EndTime:  ptTime(at),
		WinnerID: winner,
	}
}

func TestBuildTimeline(t *testing.T) {
	t1 := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(24 * time.Hour)

	t.Run("newer completed fight sorts before older event", func(t *testing.T) {
		fights := []model.Fight{completedFight(7, 1, 2, t2, pint(1))}
		events := []store.WorldEvent{{ID: 100, Type: world.EventGoalAchieved, Importance: world.ImportanceMinor, OccurredAt: t1}}

		items := buildTimeline(1, fights, events)
		require.Len(t, items, 2)
		assert.Equal(t, "fight", items[0].Kind)
		require.NotNil(t, items[0].FightID)
		assert.Equal(t, 7, *items[0].FightID)
		assert.Equal(t, "milestone", items[1].Kind)
		require.NotNil(t, items[1].EventID)
		assert.Equal(t, int64(100), *items[1].EventID)
	})

	t.Run("same occurred_at: fight before milestone, ids descending within kind", func(t *testing.T) {
		fights := []model.Fight{
			completedFight(5, 1, 2, t1, pint(1)),
			completedFight(6, 1, 3, t1, pint(1)),
		}
		events := []store.WorldEvent{
			{ID: 50, Type: world.EventGoalAchieved, OccurredAt: t1},
			{ID: 60, Type: world.EventRetirement, OccurredAt: t1},
		}

		items := buildTimeline(1, fights, events)
		require.Len(t, items, 4)
		require.NotNil(t, items[0].FightID)
		assert.Equal(t, 6, *items[0].FightID)
		require.NotNil(t, items[1].FightID)
		assert.Equal(t, 5, *items[1].FightID)
		require.NotNil(t, items[2].EventID)
		assert.Equal(t, int64(60), *items[2].EventID)
		require.NotNil(t, items[3].EventID)
		assert.Equal(t, int64(50), *items[3].EventID)
	})

	t.Run("fight_result events are excluded even when newest", func(t *testing.T) {
		events := []store.WorldEvent{
			{ID: 999, Type: world.EventFightResult, OccurredAt: t2},
			{ID: 1, Type: world.EventGoalAchieved, OccurredAt: t1},
		}

		items := buildTimeline(1, nil, events)
		require.Len(t, items, 1)
		assert.Equal(t, "milestone", items[0].Kind)
		require.NotNil(t, items[0].EventID)
		assert.Equal(t, int64(1), *items[0].EventID)
	})

	t.Run("result mapping win loss draw", func(t *testing.T) {
		fights := []model.Fight{
			completedFight(1, 1, 2, t1, pint(1)), // win
			completedFight(2, 1, 2, t1, pint(2)), // loss
			completedFight(3, 1, 2, t1, nil),     // draw
		}

		items := buildTimeline(1, fights, nil)
		require.Len(t, items, 3)
		byID := map[int]string{}
		for _, it := range items {
			require.NotNil(t, it.FightID)
			require.NotNil(t, it.Result)
			byID[*it.FightID] = *it.Result
		}
		assert.Equal(t, "win", byID[1])
		assert.Equal(t, "loss", byID[2])
		assert.Equal(t, "draw", byID[3])
	})

	t.Run("scheduled in-progress and cancelled fights are skipped", func(t *testing.T) {
		fights := []model.Fight{
			{ID: 1, Boxer1ID: 1, Boxer2ID: 2, Status: model.FightStatusScheduled, ScheduledTime: ptTime(t1)},
			{ID: 2, Boxer1ID: 1, Boxer2ID: 2, Status: model.FightStatusInProgress, EndTime: ptTime(t1)},
			{ID: 3, Boxer1ID: 1, Boxer2ID: 2, Status: model.FightStatusCancelled},
		}

		items := buildTimeline(1, fights, nil)
		assert.Empty(t, items)
	})

	t.Run("opponent slot carries the other boxer id", func(t *testing.T) {
		// I am boxer1.
		items := buildTimeline(1, []model.Fight{completedFight(1, 1, 2, t1, pint(1))}, nil)
		require.Len(t, items, 1)
		require.NotNil(t, items[0].Opponent)
		assert.Equal(t, 2, items[0].Opponent.ID)

		// I am boxer2.
		f := model.Fight{ID: 9, Boxer1ID: 2, Boxer2ID: 1, Status: model.FightStatusCompleted, EndTime: ptTime(t1), WinnerID: pint(1)}
		items = buildTimeline(1, []model.Fight{f}, nil)
		require.Len(t, items, 1)
		require.NotNil(t, items[0].Opponent)
		assert.Equal(t, 2, items[0].Opponent.ID)
	})

	t.Run("empty inputs give a non-nil empty slice", func(t *testing.T) {
		items := buildTimeline(1, nil, nil)
		assert.NotNil(t, items)
		assert.Empty(t, items)
	})
}

func TestAgeAtTime(t *testing.T) {
	asOf := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)

	t.Run("zero gameNow falls back to the recorded age", func(t *testing.T) {
		b := &model.Boxer{Age: 25, AgeAsOf: &asOf}
		assert.Equal(t, 25, ageAtTime(b, time.Time{}))
	})

	t.Run("nil AgeAsOf falls back to the recorded age", func(t *testing.T) {
		b := &model.Boxer{Age: 25}
		assert.Equal(t, 25, ageAtTime(b, asOf.Add(800*24*time.Hour)))
	})

	t.Run("age advances by whole elapsed years", func(t *testing.T) {
		b := &model.Boxer{Age: 25, AgeAsOf: &asOf}
		// 740 days > 2 x 365.25 => +2 (whole-year arithmetic per domain.AgeAt).
		assert.Equal(t, 27, ageAtTime(b, asOf.Add(740*24*time.Hour)))
	})
}

func TestMatchStage(t *testing.T) {
	// age 19, level 1, 2 fights => rookie (age <= 21, fights < 10).
	b := &model.Boxer{Age: 19, Level: 1, Wins: 2}

	t.Run("true when the classified stage equals the filter", func(t *testing.T) {
		assert.True(t, matchStage(b, time.Time{}, domain.StageRookie))
	})

	t.Run("false when the classified stage differs", func(t *testing.T) {
		assert.False(t, matchStage(b, time.Time{}, domain.StageVeteran))
	})
}
