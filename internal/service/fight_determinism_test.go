package service

import (
	"context"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/boxer"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/store"
)

func numField(m map[string]interface{}, key string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

func strField(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// TestFightExecution_Determinism pins MAT-114's determinism contract through the
// MAT-194 execution path: two identical matchups — same boxer stats, same fight
// configuration, fresh databases so the fight id and both boxer ids are identical
// (the engine seed inputs) — must produce byte-identical outcomes: winner, final
// healths, round count, method, and career records.
func TestFightExecution_Determinism(t *testing.T) {
	type outcome struct {
		winnerID   int
		h1         float64
		h2         float64
		round      int
		method     string
		knockout   bool
		wins       [2]int // [boxer1, boxer2]
		losses     [2]int
		experience [2]float64
	}

	run := func(name string) outcome {
		t.Helper()

		testDB, aiID, oppID := setupGoalsTest(t)
		ctx := context.Background()
		boxerStore := store.NewBoxerStore(testDB)
		fightStore := store.NewFightStore(testDB)

		cfg := fightConfig()
		fightSvc := fight.NewFightService(fightStore, boxerStore, cfg, boxer.NewBoxerService(boxerStore), nil)

		startAt := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC).Add(-time.Hour)
		fid, err := fightStore.Create(ctx, aiID, oppID, &startAt, 12)
		if err != nil {
			t.Fatalf("%s: create fight: %v", name, err)
		}
		if err := fightSvc.SimulateFight(int(fid)); err != nil {
			t.Fatalf("%s: SimulateFight: %v", name, err)
		}

		f, err := fightStore.GetByID(ctx, domain.FightID(fid))
		if err != nil {
			t.Fatalf("%s: GetByID: %v", name, err)
		}
		if f.WinnerID == nil {
			t.Fatalf("%s: completed fight has no winner", name)
		}

		var o outcome
		o.winnerID = *f.WinnerID
		rf, _ := numField(f.Data, "round")
		o.round = int(rf)
		o.h1, _ = numField(f.Data, "boxer1_health")
		o.h2, _ = numField(f.Data, "boxer2_health")
		o.method = strField(f.Data, "method")
		if ko, ok := f.Data["is_knockout"].(bool); ok {
			o.knockout = ko
		}

		var w1, l1, w2, l2 int
		var x1, x2 float64
		if err := testDB.QueryRowContext(ctx, `
			SELECT wins, losses, experience, (SELECT wins FROM boxers WHERE id = $2),
			       (SELECT losses FROM boxers WHERE id = $2), (SELECT experience FROM boxers WHERE id = $2)
			FROM boxers WHERE id = $1`, int(aiID), int(oppID)).
			Scan(&w1, &l1, &x1, &w2, &l2, &x2); err != nil {
			t.Fatalf("%s: read career records: %v", name, err)
		}
		o.wins = [2]int{w1, w2}
		o.losses = [2]int{l1, l2}
		o.experience = [2]float64{x1, x2}
		return o
	}

	a := run("A")
	b := run("B")

	if a.winnerID != b.winnerID {
		t.Errorf("winner mismatch: A=%d B=%d", a.winnerID, b.winnerID)
	}
	if a.h1 != b.h1 || a.h2 != b.h2 {
		t.Errorf("final health mismatch: A=(%.6f, %.6f) B=(%.6f, %.6f)", a.h1, a.h2, b.h1, b.h2)
	}
	if a.round != b.round {
		t.Errorf("round mismatch: A=%d B=%d", a.round, b.round)
	}
	if a.method != b.method {
		t.Errorf("method mismatch: A=%q B=%q", a.method, b.method)
	}
	if a.knockout != b.knockout {
		t.Errorf("knockout mismatch: A=%v B=%v", a.knockout, b.knockout)
	}
	if a.wins != b.wins || a.losses != b.losses || a.experience != b.experience {
		t.Errorf("career record mismatch: A=(%v/%v exp %v) B=(%v/%v exp %v)",
			a.wins, a.losses, a.experience, b.wins, b.losses, b.experience)
	}
}
