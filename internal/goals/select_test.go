package goals

import (
	"reflect"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

func baseSnapshot() Snapshot {
	return Snapshot{
		BoxerID:    7,
		Archetype:  "grinder",
		Aggression: 50,
		Discipline: 50,
		Ambition:   50,
		Caution:    20,
		Potential:  60,
		Wins:       10,
		Losses:     5,
		Draws:      1,
		Knockouts:  3,
		Rank:       15,
		Strength:   70,
		Defense:    60,
		Agility:    65,
		MinActive:  1,
		MaxActive:  3,
		MaxAge:     30 * 24 * time.Hour,
		Now:        domain.FromTime(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)),
		Seed:       1,
		RivalPool:  []int{3, 4, 5, 6, 8},
	}
}

func hasType(gs []model.Goal, typ string) bool {
	for _, g := range gs {
		if g.Type == typ {
			return true
		}
	}
	return false
}

func TestSelect_CountBounds(t *testing.T) {
	for seed := int64(1); seed <= 50; seed++ {
		s := baseSnapshot()
		s.Seed = seed
		gs := Select(s)
		if len(gs) < s.MinActive || len(gs) > s.MaxActive {
			t.Fatalf("seed %d: got %d goals, want between %d and %d", seed, len(gs), s.MinActive, s.MaxActive)
		}
	}
}

// Plan defect note (ruling): with the plan's priority formulas, for
// Ambition > 60 the win_streak_target (0.3+A/150) outranks record_target
// (0.4+A/200), so "high Ambition" cannot put record_target in the top 2.
// Ambition=50 (high relative to the low Aggression/Discipline) does:
// rank=1.0, record=0.65, streak≈0.633, skill=0.45, rival=0.367.
func TestSelect_DrivesOrderCandidates(t *testing.T) {
	s := baseSnapshot()
	s.Ambition = 50
	s.Aggression = 10
	s.Discipline = 10
	s.MinActive = 2
	s.MaxActive = 2 // fix n so the returned set is exactly the top 2

	gs := Select(s)
	if len(gs) != 2 {
		t.Fatalf("got %d goals, want 2", len(gs))
	}
	if gs[0].Type != "rank_target" {
		t.Fatalf("top goal = %q, want rank_target", gs[0].Type)
	}
	if !hasType(gs, "record_target") {
		t.Fatalf("top 2 %v, want rank_target and record_target", typesOf(gs))
	}

	// High aggression drives rival_challenge into the selection.
	s2 := baseSnapshot()
	s2.Aggression = 100
	s2.Ambition = 0
	s2.Discipline = 0
	s2.MinActive = 2
	s2.MaxActive = 2
	gs2 := Select(s2)
	if !hasType(gs2, "rival_challenge") {
		t.Fatalf("high-aggression selection %v, want rival_challenge", typesOf(gs2))
	}
}

func TestSelect_ReplayDeterminism(t *testing.T) {
	s := baseSnapshot()
	a := Select(s)
	b := Select(s)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("same snapshot produced different goals:\n%#v\n%#v", a, b)
	}

	// A different seed must (with overwhelming probability) change the output:
	// with a non-empty pool and variable count, identical output across all
	// these seed pairs would mean the rng is unused.
	anyDifferent := false
	for seed := int64(1); seed <= 20; seed++ {
		s1 := baseSnapshot()
		s1.Seed = seed
		s2 := baseSnapshot()
		s2.Seed = seed + 1
		if !reflect.DeepEqual(Select(s1), Select(s2)) {
			anyDifferent = true
			break
		}
	}
	if !anyDifferent {
		t.Fatal("seeds 1..21 all produced identical goal sets; rng not being used")
	}
}

func TestSelect_EmptyPoolNoRival(t *testing.T) {
	s := baseSnapshot()
	s.RivalPool = nil
	gs := Select(s)
	if hasType(gs, "rival_challenge") {
		t.Fatalf("empty pool produced rival_challenge goal")
	}
}

func TestSelect_PoolExcludesSelf(t *testing.T) {
	s := baseSnapshot()
	s.RivalPool = []int{3, int(s.BoxerID), 4}
	gs := Select(s)
	for _, g := range gs {
		if id, ok := g.Params["boxer_id"]; ok {
			if iv, is := id.(int); is && iv == int(s.BoxerID) {
				t.Fatalf("self id %d leaked into rival_challenge params", s.BoxerID)
			}
		}
	}
	// Pool containing only self behaves as an empty pool.
	s2 := baseSnapshot()
	s2.RivalPool = []int{int(s2.BoxerID)}
	gs2 := Select(s2)
	if hasType(gs2, "rival_challenge") {
		t.Fatal("self-only pool produced rival_challenge goal")
	}
}

func typesOf(gs []model.Goal) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.Type
	}
	return out
}
