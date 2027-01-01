//go:build integration

package integration

import (
	"context"
	"database/sql"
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

// careerE2EHarness drives the MAT-188 career service over an isolated test DB:
// one AI boxer (persona), one opponent, one bare player boxer — all wired
// through a CareerService built with a nil redis client (pins the no-cache path).
type careerE2EHarness struct {
	t      *testing.T
	ctx    context.Context
	db     *sql.DB
	boxer  *store.BoxerStore
	fs     *store.FightStore
	wes    *store.WorldEventStore
	ps     *store.PersonaStore
	svc    *service.CareerService
	aiID   int
	oppID  int
	bareID int
}

func newCareerE2EHarness(t *testing.T) *careerE2EHarness {
	t.Helper()
	testDB, cleanup := db.FreshDatabaseWithMigrations(t, "career_e2e", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	h := &careerE2EHarness{
		t:     t,
		ctx:   context.Background(),
		db:    testDB,
		boxer: store.NewBoxerStore(testDB),
		fs:    store.NewFightStore(testDB),
		wes:   store.NewWorldEventStore(testDB),
		ps:    store.NewPersonaStore(testDB),
	}
	// nil redis: every case below exercises the no-cache path.
	h.svc = service.NewCareerService(h.boxer, h.fs, h.wes, h.ps, testDB, nil, logger.New("career_e2e_test"))

	h.oppID = h.newBoxer("CareerOpp")
	h.bareID = h.newBoxer("CareerBare")
	h.aiID = h.newBoxer("CareerAI")
	require.NoError(t, h.ps.Upsert(h.ctx, &model.Persona{
		BoxerID:    h.aiID,
		Archetype:  "brawler",
		Aggression: 80,
		Discipline: 30,
		Ambition:   60,
		Caution:    20,
		Potential:  75,
	}))
	return h
}

func (h *careerE2EHarness) newBoxer(name string) int {
	h.t.Helper()
	var uid int
	if err := h.db.QueryRowContext(h.ctx,
		`INSERT INTO users (username, email, hashed_password, created_at, updated_at)
		 VALUES (gen_random_uuid()::text, gen_random_uuid()::text, 'hashed', NOW(), NOW())
		 RETURNING id`).Scan(&uid); err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	b := &model.Boxer{
		UserID: uid, Name: name,
		Health: 100, Energy: 100,
		Strength: 70, Defense: 60, Agility: 80,
		Level: 2,
		Age:   19,
	}
	if err := h.boxer.Create(h.ctx, b); err != nil {
		h.t.Fatalf("create boxer: %v", err)
	}
	return b.ID
}

func (h *careerE2EHarness) seedCompletedWin(winnerID, loserID int) int {
	h.t.Helper()
	st := time.Now().Truncate(time.Microsecond)
	fid, err := h.fs.Create(h.ctx, domain.BoxerID(winnerID), domain.BoxerID(loserID), &st, 12)
	require.NoError(h.t, err, "create fight")
	_, err = h.db.ExecContext(h.ctx,
		"UPDATE fights SET status = 'completed', winner_id = $1, end_time = NOW() WHERE id = $2",
		winnerID, int(fid))
	require.NoError(h.t, err, "complete fight")
	return int(fid)
}

func (h *careerE2EHarness) seedEvent(e world.Event) {
	h.t.Helper()
	_, err := h.wes.Insert(h.ctx, e)
	require.NoError(h.t, err, "insert world event")
}

func TestCareer(t *testing.T) {
	h := newCareerE2EHarness(t)

	t.Run("timeline merges completed fight and milestone", func(t *testing.T) {
		// Milestone first so the completed fight (NOW) is strictly newer.
		now := time.Now().Truncate(time.Microsecond)
		h.seedEvent(world.Event{
			Type: world.EventGoalAchieved, Importance: world.ImportanceMinor,
			ActorID: h.aiID, Data: map[string]any{"goal_type": "title"}, OccurredAt: now,
		})
		fightID := h.seedCompletedWin(h.aiID, h.oppID)
		// fight_result for the same fight must be excluded from the timeline.
		h.seedEvent(world.Event{
			Type: world.EventFightResult, Importance: world.ImportanceMinor,
			ActorID: h.aiID, FightID: fightID, OccurredAt: time.Now().Truncate(time.Microsecond),
		})

		view, err := h.svc.TimelineView(h.ctx, h.aiID)
		require.NoError(t, err)
		require.Len(t, view.Items, 2)

		// Newer completed fight sorts first; fight_result absent.
		assert.Equal(t, "fight", view.Items[0].Type)
		require.NotNil(t, view.Items[0].FightID)
		assert.Equal(t, fightID, *view.Items[0].FightID)
		require.NotNil(t, view.Items[0].Opponent)
		assert.Equal(t, h.oppID, view.Items[0].Opponent.ID)
		assert.Equal(t, "CareerOpp", view.Items[0].Opponent.Name)
		assert.Contains(t, view.Items[0].Label, "vs CareerOpp")

		assert.Equal(t, "goal", view.Items[1].Type)
		assert.Equal(t, "Achieved goal (title)", view.Items[1].Label)
	})

	t.Run("player boxer with nothing returns empty", func(t *testing.T) {
		view, err := h.svc.TimelineView(h.ctx, h.bareID)
		require.NoError(t, err)
		assert.NotNil(t, view.Items)
		assert.Empty(t, view.Items)
	})

	t.Run("unknown id returns ErrBoxerNotFound", func(t *testing.T) {
		_, err := h.svc.TimelineView(h.ctx, 999999)
		require.Error(t, err)
		assert.ErrorIs(t, err, service.ErrBoxerNotFound)
	})

	t.Run("rivalry events appear on both sides of the pair", func(t *testing.T) {
		// Rivalry emitters store actor=lo / target=hi (MAT-205). The timeline
		// fetch must deliver rivalry rows to BOTH members, not just the actor.
		// Use a fresh pair so no earlier subtest's events pollute the counts.
		now := time.Now().Truncate(time.Microsecond)
		lo := h.newBoxer("RivLo")
		hi := h.newBoxer("RivHi")
		if lo > hi {
			lo, hi = hi, lo
		}
		h.seedEvent(world.Event{
			Type: world.EventRivalryFormed, Importance: world.ImportanceMajor,
			ActorID: lo, TargetID: hi, OccurredAt: now,
		})

		for _, id := range []int{lo, hi} {
			view, err := h.svc.TimelineView(h.ctx, id)
			require.NoError(t, err)
			require.Len(t, view.Items, 1, "boxer %d must see the rivalry event", id)
			assert.Equal(t, "rivalry", view.Items[0].Type)
			assert.Contains(t, view.Items[0].Label, "became a rival")
		}
	})

	t.Run("roster contains AI boxer and excludes players", func(t *testing.T) {
		out, err := h.svc.AIBoxers(h.ctx, service.AIBoxerFilter{})
		require.NoError(t, err)
		require.NotEmpty(t, out)

		var ai *model.AIBoxerSummary
		for i := range out {
			switch out[i].ID {
			case h.aiID:
				ai = &out[i]
			case h.oppID, h.bareID:
				t.Fatalf("player boxer %d leaked into the AI roster", out[i].ID)
			}
		}
		require.NotNil(t, ai, "AI boxer missing from roster")
		assert.Equal(t, "CareerAI", ai.Name)
		assert.Equal(t, "brawler", ai.Archetype)
		assert.Equal(t, 80.0, ai.Traits.Aggression)
		assert.Equal(t, 75.0, ai.Potential)
		assert.False(t, ai.Retired)
		assert.NotEmpty(t, ai.CareerStage)
	})

	t.Run("stage filter is consistent with ClassifyStage", func(t *testing.T) {
		b, err := h.boxer.GetByID(h.ctx, domain.BoxerID(h.aiID))
		require.NoError(t, err)
		stage := domain.ClassifyStage(b.Age, b.Level, b.Wins+b.Losses+b.Draws)

		out, err := h.svc.AIBoxers(h.ctx, service.AIBoxerFilter{Stage: domain.StageRookie})
		require.NoError(t, err)
		found := false
		for _, s := range out {
			if s.ID == h.aiID {
				found = true
			}
		}
		assert.Equal(t, stage == domain.StageRookie, found)

		// A stage no boxer matches → empty, no error.
		other := domain.StageVeteran
		if other == stage {
			other = domain.StageRookie
		}
		out, err = h.svc.AIBoxers(h.ctx, service.AIBoxerFilter{Stage: other})
		require.NoError(t, err)
		assert.Empty(t, out)
	})

	t.Run("invalid stage is rejected", func(t *testing.T) {
		_, err := h.svc.AIBoxers(h.ctx, service.AIBoxerFilter{Stage: domain.CareerStage("not_a_stage")})
		require.Error(t, err)
	})
}

func TestCareerTimelineService(t *testing.T) {
	h := newCareerE2EHarness(t)

	// Seed a career window: goal event (older), completed win (newer, via
	// seedCompletedWin → NOW), a rank_movement carrying post_rank 5, and a
	// fight_result that must never surface as an item.
	now := time.Now().Truncate(time.Microsecond)
	h.seedEvent(world.Event{
		Type: world.EventGoalAchieved, Importance: world.ImportanceMinor,
		ActorID: h.aiID, Data: map[string]any{"goal_type": "rank_target"}, OccurredAt: now.Add(-time.Hour),
	})
	fightID := h.seedCompletedWin(h.aiID, h.oppID)
	h.seedEvent(world.Event{
		Type: world.EventRankMovement, Importance: world.ImportanceMinor,
		ActorID: h.aiID, FightID: fightID, Data: map[string]any{"pre_rank": 9.0, "post_rank": 5.0},
		OccurredAt: now.Add(-30 * time.Minute),
	})
	h.seedEvent(world.Event{
		Type: world.EventFightResult, Importance: world.ImportanceMinor,
		ActorID: h.aiID, FightID: fightID, OccurredAt: now,
	})

	view, err := h.svc.TimelineView(h.ctx, h.aiID)
	require.NoError(t, err)
	require.NotNil(t, view)

	// Items: the completed fight + the goal event; fight_result excluded.
	var types []string
	for _, it := range view.Items {
		types = append(types, it.Type)
	}
	assert.Contains(t, types, "fight")
	assert.Contains(t, types, "goal")
	assert.NotContains(t, types, "fight_result")
	assert.Len(t, view.Items, 2)

	// Newest first: the fight (NOW) precedes the goal event (NOW-1h).
	assert.Equal(t, "fight", view.Items[0].Type)

	// Summary computed from the same window.
	assert.Equal(t, 5, view.Summary.PeakRank)
	assert.GreaterOrEqual(t, view.Summary.LongestStreak, 1)
	require.NotNil(t, view.Summary.CareerSpan)
	assert.False(t, view.Summary.Retired)
}

func TestCareerTimeline_EmptyBoxer(t *testing.T) {
	h := newCareerE2EHarness(t)

	// bareID has no fights and no events: empty timeline, 200-shaped result.
	view, err := h.svc.TimelineView(h.ctx, h.bareID)
	require.NoError(t, err)
	require.NotNil(t, view)
	assert.Empty(t, view.Items)
	assert.Nil(t, view.Summary.CareerSpan)
	assert.Nil(t, view.Summary.BestWin)
	assert.Equal(t, 0, view.Summary.PeakRank)
	assert.False(t, view.Summary.Retired)
}

func TestCareerTimeline_UnknownBoxer(t *testing.T) {
	h := newCareerE2EHarness(t)

	_, err := h.svc.TimelineView(h.ctx, 999999)
	assert.ErrorIs(t, err, service.ErrBoxerNotFound)
}
