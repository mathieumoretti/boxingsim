package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

var curateNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func curatedFight(id, b1, b2 int, winner *int, end time.Time, data map[string]any) model.Fight {
	return model.Fight{
		ID: id, Boxer1ID: b1, Boxer2ID: b2,
		Status: model.FightStatusCompleted, EndTime: &end,
		WinnerID: winner, Data: data,
	}
}

func intPtr(v int) *int { return &v }

func TestCurate_FightLabels(t *testing.T) {
	cases := []struct {
		name     string
		winner   *int
		data     map[string]any
		wantType string
		wantLbl  string
	}{
		{"KO win", intPtr(5), map[string]any{"is_knockout": true, "method": "knockout"}, "fight", "Knockout win vs #9"},
		{"decision win", intPtr(5), map[string]any{"is_knockout": false}, "fight", "Won by decision vs #9"},
		{"KO loss", intPtr(9), map[string]any{"is_knockout": true}, "fight", "Lost by knockout to #9"},
		{"decision loss", intPtr(9), map[string]any{}, "fight", "Lost by decision to #9"},
		{"draw", nil, map[string]any{}, "fight", "Drew with #9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fights := []model.Fight{curatedFight(1, 5, 9, tc.winner, curateNow, tc.data)}
			items := curateTimeline(5, fights, nil, nil)
			require.Len(t, items, 1)
			assert.Equal(t, tc.wantType, items[0].Type)
			assert.Equal(t, tc.wantLbl, items[0].Label)
			require.NotNil(t, items[0].Opponent)
			assert.Equal(t, 9, items[0].Opponent.ID)
			require.NotNil(t, items[0].FightID)
			assert.Equal(t, 1, *items[0].FightID)
		})
	}
}

func TestCurate_FightLabelUsesKnownName(t *testing.T) {
	fights := []model.Fight{curatedFight(1, 5, 9, intPtr(5), curateNow, map[string]any{})}
	items := curateTimeline(5, fights, nil, map[int]string{9: "Iron Mike"})
	require.Len(t, items, 1)
	assert.Equal(t, "Won by decision vs Iron Mike", items[0].Label)
	assert.Equal(t, "Iron Mike", items[0].Opponent.Name)
}

func TestCurate_EventLabels(t *testing.T) {
	cases := []struct {
		name    string
		ev      world.EventType
		data    map[string]any
		wantLbl string
	}{
		{"upset win", world.EventUpset, map[string]any{"loser_pre_rank": 12.0, "rank_gap": 9}, "Upset win over #12 ranked #9"},
		{"milestone first_win", world.EventCareerMilestone, map[string]any{"kind": "first_win"}, "First professional win"},
		{"milestone first_ko", world.EventCareerMilestone, map[string]any{"kind": "first_ko"}, "First knockout"},
		{"milestone streak_3", world.EventCareerMilestone, map[string]any{"kind": "streak_3", "streak": 4.0}, "Three-fight winning streak (4)"},
		{"milestone loss_to_higher_ranked", world.EventCareerMilestone, map[string]any{"kind": "loss_to_higher_ranked"}, "Lost to a higher-ranked opponent"},
		{"goal achieved with type", world.EventGoalAchieved, map[string]any{"goal_type": "rank_target"}, "Achieved goal (rank_target)"},
		{"goal achieved bare", world.EventGoalAchieved, map[string]any{}, "Achieved a career goal"},
		{"setback comeback", world.EventGoalSetbackComeback, map[string]any{}, "Setback and comeback"},
		{"retirement with age", world.EventRetirement, map[string]any{"age": 34.0}, "Retired at age 34"},
		{"retirement bare", world.EventRetirement, map[string]any{}, "Retired"},
		{"rivalry formed", world.EventRivalryFormed, map[string]any{}, "#9 became a rival"},
		{"rivalry escalated", world.EventRivalryEscalated, map[string]any{}, "Rivalry with #9 intensified"},
		{"rivalry expired", world.EventRivalryExpired, map[string]any{}, "Rivalry with #9 faded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := []store.WorldEvent{{
				ID: 100, Type: tc.ev, Importance: world.ImportanceMinor,
				ActorID: 5, TargetID: 9, Data: tc.data, OccurredAt: curateNow,
			}}
			items := curateTimeline(5, nil, events, nil)
			require.Len(t, items, 1, "event must produce exactly one item")
			assert.Equal(t, tc.wantLbl, items[0].Label)
		})
	}
}

// TestCurate_RivalryRoleResolution pins the pure role ladder: given a rivalry
// row, each member's perspective resolves the other as opponent. Fetch-side
// coverage (the store actually delivering target-role rows to both members)
// is pinned by the integration test "rivalry events appear on both sides of
// the pair" in internal/integration/career_test.go — the COALESCE filter used
// by the generic world feed does NOT deliver them there (MAT-206 review).
func TestCurate_RivalryRoleResolution(t *testing.T) {
	ev := store.WorldEvent{
		ID: 7, Type: world.EventRivalryFormed, Importance: world.ImportanceMinor,
		ActorID: 5, TargetID: 9, OccurredAt: curateNow,
	}

	// myID = actor (lo side): opponent is the target.
	items := curateTimeline(5, nil, []store.WorldEvent{ev}, nil)
	require.Len(t, items, 1)
	assert.Equal(t, "#9 became a rival", items[0].Label)
	require.NotNil(t, items[0].Opponent)
	assert.Equal(t, 9, items[0].Opponent.ID)

	// myID = target (hi side): opponent is the actor — still labeled, never skipped.
	items = curateTimeline(9, nil, []store.WorldEvent{ev}, nil)
	require.Len(t, items, 1)
	assert.Equal(t, "#5 became a rival", items[0].Label)
	assert.Equal(t, 5, items[0].Opponent.ID)
}

func TestCurate_RetirementTargetRoleSkipped(t *testing.T) {
	// A retirement event where the boxer is only the target (defensive: emitters
	// set actor only, but role resolution must not mislabel).
	events := []store.WorldEvent{{
		ID: 1, Type: world.EventRetirement, Importance: world.ImportanceMinor,
		ActorID: 0, TargetID: 5, OccurredAt: curateNow,
	}}
	items := curateTimeline(5, nil, events, nil)
	assert.Empty(t, items, "target-role retirement rows are skipped")
}

func TestCurate_UnknownOpponentName(t *testing.T) {
	fights := []model.Fight{curatedFight(1, 5, 7, intPtr(9), curateNow, map[string]any{})}
	items := curateTimeline(5, fights, nil, map[int]string{}) // names lookup misses
	require.Len(t, items, 1)
	assert.Equal(t, "Lost by decision to #7", items[0].Label)
	assert.NotContains(t, items[0].Label, "<nil>")
}

func TestCurate_ExcludesUncurated(t *testing.T) {
	fights := []model.Fight{
		curatedFight(1, 5, 9, intPtr(5), curateNow, map[string]any{}),
		{ID: 2, Boxer1ID: 5, Boxer2ID: 9, Status: model.FightStatusCancelled, WinnerID: intPtr(5)}, // not completed
	}
	events := []store.WorldEvent{
		{ID: 10, Type: world.EventFightResult, Importance: world.ImportanceMinor, ActorID: 5, OccurredAt: curateNow},
		{ID: 11, Type: world.EventRankMovement, Importance: world.ImportanceMinor, ActorID: 5, Data: map[string]any{"pre_rank": 10.0, "post_rank": 8.0}, OccurredAt: curateNow},
	}
	items := curateTimeline(5, fights, events, nil)
	require.Len(t, items, 1, "only the completed fight survives")
	assert.Equal(t, "fight", items[0].Type)
}

func TestCurate_OrderingAndTieBreak(t *testing.T) {
	t1 := curateNow.Add(-2 * time.Hour)
	fights := []model.Fight{curatedFight(1, 5, 9, intPtr(5), t1, map[string]any{})}
	events := []store.WorldEvent{
		{ID: 20, Type: world.EventGoalAchieved, Importance: world.ImportanceMinor, ActorID: 5, OccurredAt: curateNow},
		{ID: 21, Type: world.EventRetirement, Importance: world.ImportanceMinor, ActorID: 5, OccurredAt: t1}, // tie with fight
	}
	items := curateTimeline(5, fights, events, nil)
	require.Len(t, items, 3)
	// Newest first.
	assert.Equal(t, "goal", items[0].Type)
	// Tie at t1: fight sorts before event.
	assert.Equal(t, "fight", items[1].Type)
	assert.Equal(t, "retirement", items[2].Type)

	// Two event items at the same time → higher id first (id desc tiebreak).
	events2 := []store.WorldEvent{
		{ID: 30, Type: world.EventGoalAchieved, Importance: world.ImportanceMinor, ActorID: 5, OccurredAt: t1},
		{ID: 31, Type: world.EventRetirement, Importance: world.ImportanceMinor, ActorID: 5, OccurredAt: t1},
	}
	items2 := curateTimeline(5, nil, events2, nil)
	require.Len(t, items2, 2)
	assert.Equal(t, "retirement", items2[0].Type) // id 31 before id 30
	assert.Equal(t, "goal", items2[1].Type)
}

func TestCurateSummary_PeakRankMidCareerLoss(t *testing.T) {
	boxer := &model.Boxer{ID: 5}
	events := []store.WorldEvent{
		{ID: 1, Type: world.EventRankMovement, ActorID: 5, Data: map[string]any{"post_rank": 10.0}, OccurredAt: curateNow.Add(-3 * time.Hour)},
		{ID: 2, Type: world.EventRankMovement, ActorID: 5, Data: map[string]any{"post_rank": 4.0}, OccurredAt: curateNow.Add(-2 * time.Hour)},
		{ID: 3, Type: world.EventRankMovement, ActorID: 5, Data: map[string]any{"post_rank": 6.0}, OccurredAt: curateNow.Add(-time.Hour)},
	}
	s := curateSummary(boxer, nil, nil, events, nil)
	assert.Equal(t, 4, s.PeakRank)
}

func TestCurateSummary_PeakRankNeverRanked(t *testing.T) {
	s := curateSummary(&model.Boxer{ID: 5}, nil, nil, nil, nil)
	assert.Equal(t, 0, s.PeakRank)
}

func TestCurateSummary_LongestStreakWalk(t *testing.T) {
	// Completed fights newest-first: W, W, L, W, W → longest leading run is 2.
	base := curateNow
	mk := func(id int, win bool) model.Fight {
		w := intPtr(5)
		if !win {
			w = intPtr(9)
		}
		return curatedFight(id, 5, 9, w, base.Add(time.Duration(id)*time.Hour), map[string]any{})
	}
	fights := []model.Fight{mk(5, true), mk(4, true), mk(3, false), mk(2, true), mk(1, true)}
	s := curateSummary(&model.Boxer{ID: 5}, nil, fights, nil, nil)
	assert.Equal(t, 2, s.LongestStreak)
}

func TestCurateSummary_BestWinPrefersHigherRankedOpponent(t *testing.T) {
	base := curateNow
	// Two wins: vs unranked (pre-rank 0) and vs ranked #3. Best = the #3 win.
	fights := []model.Fight{
		curatedFight(1, 5, 9, intPtr(5), base.Add(time.Hour), map[string]any{"boxer1_pre_rank": 20.0, "boxer2_pre_rank": 0.0}),
		curatedFight(2, 5, 7, intPtr(5), base.Add(2*time.Hour), map[string]any{"boxer1_pre_rank": 20.0, "boxer2_pre_rank": 3.0}),
	}
	s := curateSummary(&model.Boxer{ID: 5}, nil, fights, nil, map[int]string{7: "Iron Mike"})
	require.NotNil(t, s.BestWin)
	assert.Equal(t, 7, s.BestWin.OpponentID)
	assert.Equal(t, "Iron Mike", s.BestWin.OpponentName)
	assert.Equal(t, 2, s.BestWin.FightID)
}

func TestCurateSummary_RetiredStateFromBoxerRow(t *testing.T) {
	retiredAt := curateNow.Add(-time.Hour)
	s := curateSummary(&model.Boxer{ID: 5, RetiredAt: &retiredAt}, nil, nil, nil, nil)
	assert.True(t, s.Retired)
	require.NotNil(t, s.RetiredAt)
	assert.Equal(t, retiredAt, *s.RetiredAt)
}

func TestCurateSummary_CareerSpan(t *testing.T) {
	t0 := curateNow.Add(-48 * time.Hour)
	items := []model.CuratedItem{
		{OccurredAt: t0, Type: "fight", Label: "x"},
		{OccurredAt: curateNow, Type: "goal", Label: "y"},
	}
	s := curateSummary(&model.Boxer{ID: 5}, items, nil, nil, nil)
	require.NotNil(t, s.CareerSpan)
	assert.Equal(t, t0, s.CareerSpan.First)
	assert.Equal(t, curateNow, s.CareerSpan.Last)
}

func TestCurateSummary_EmptyWindow(t *testing.T) {
	s := curateSummary(&model.Boxer{ID: 5}, nil, nil, nil, nil)
	assert.Nil(t, s.CareerSpan)
	assert.Nil(t, s.BestWin)
	assert.False(t, s.Retired)
	assert.Equal(t, 0, s.PeakRank)
	assert.Equal(t, 0, s.LongestStreak)
}
