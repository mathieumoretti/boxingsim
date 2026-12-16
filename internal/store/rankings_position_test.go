package store

import (
	"context"
	"testing"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// TestRankingsStore_GetRankingByPosition_ObservesRosterOrder pins that a boxer's
// position is computed against the full roster: the lower-record boxer must
// rank below the higher-record boxer, not report rank 1.
func TestRankingsStore_GetRankingByPosition_ObservesRosterOrder(t *testing.T) {
	testDB := setupTestDB(t)
	if testDB == nil {
		t.Skip("no test database")
	}
	ctx := context.Background()
	boxers := setupTestBoxers(t, ctx, testDB, NewBoxerStore(testDB))
	boxerStore := NewBoxerStore(testDB)

	// Unambiguous roster order: 10 wins > 2 wins > 0 wins (boxer C untouched).
	for id, wins := range map[domain.BoxerID]int{boxers[0]: 10, boxers[1]: 2} {
		b, err := boxerStore.GetByID(ctx, id)
		if err != nil {
			t.Fatalf("get boxer: %v", err)
		}
		b.Wins = wins
		if err := boxerStore.Update(ctx, b); err != nil {
			t.Fatalf("set wins: %v", err)
		}
	}

	rankings := NewRankingsStore(testDB)
	posA, err := rankings.GetRankingByPosition(ctx, int(boxers[0]), model.RankingByPowerScore)
	if err != nil {
		t.Fatalf("position boxer A: %v", err)
	}
	if posA.Rank != 1 {
		t.Fatalf("boxer A (10 wins) rank = %d, want 1", posA.Rank)
	}
	posB, err := rankings.GetRankingByPosition(ctx, int(boxers[1]), model.RankingByPowerScore)
	if err != nil {
		t.Fatalf("position boxer B: %v", err)
	}
	if posB.Rank != 2 {
		t.Fatalf("boxer B (2 wins) rank = %d, want 2 (position must observe the roster order)", posB.Rank)
	}
}
