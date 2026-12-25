package store

import (
	"context"
	"testing"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// TestRankingsExcludeRetired verifies a retired boxer is absent from the
// rankings list, the nearby window, the single-boxer rank, and the total
// boxer count (MAT-187).
func TestRankingsExcludeRetired(t *testing.T) {
	testDB := setupTestDB(t)
	ctx := context.Background()
	boxerStore := NewBoxerStore(testDB)
	ids := setupTestBoxers(t, ctx, testDB, boxerStore) // 3 boxers

	retire := func(id domain.BoxerID) {
		if _, err := testDB.ExecContext(ctx,
			"UPDATE boxers SET retired_at = NOW() WHERE id = $1", int(id)); err != nil {
			t.Fatalf("retire boxer %d: %v", id, err)
		}
	}
	retire(ids[0])
	retire(ids[1])
	active := ids[2]

	rs := NewRankingsStore(testDB)

	if n, err := rs.GetTotalBoxerCount(ctx); err != nil || n != 1 {
		t.Fatalf("GetTotalBoxerCount = %d (err %v), want 1 (only the active boxer)", n, err)
	}

	list, err := rs.GetRankings(ctx, model.RankingByPowerScore, 100)
	if err != nil {
		t.Fatalf("GetRankings: %v", err)
	}
	if len(list) != 1 || list[0].ID != int(active) {
		t.Fatalf("GetRankings = %d boxers (first ID %d), want exactly the active boxer %d",
			len(list), list[0].ID, int(active))
	}

	nearby, err := rs.GetNearbyRankings(ctx, int(active), model.RankingByPowerScore, 5)
	if err != nil {
		t.Fatalf("GetNearbyRankings: %v", err)
	}
	for _, b := range nearby {
		if b.ID == int(ids[0]) || b.ID == int(ids[1]) {
			t.Fatalf("nearby rankings include retired boxer %d", b.ID)
		}
	}

	if _, err := rs.GetRankingByPosition(ctx, int(ids[0]), model.RankingByPowerScore); err == nil {
		t.Fatalf("GetRankingByPosition for a retired boxer succeeded, want an error")
	}
}
