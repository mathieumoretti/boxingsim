package availability

import (
	"testing"
	"time"
)

// base returns an all-clear input: active, rested, healthy, no upcoming fight.
func base(now time.Time) Input {
	return Input{
		FatigueScore: 10,
		Health:       90,
		Now:          now,
	}
}

// TestCheck_AllClearPasses verifies an available boxer passes with no reason.
func TestCheck_AllClearPasses(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ok, reason := Check(base(now))
	if !ok {
		t.Fatalf("expected available, got blocked by %q", reason)
	}
	if reason != "" {
		t.Fatalf("expected empty reason, got %q", reason)
	}
}

// TestCheck_ReasonTruthTable verifies each gating reason fires with its code.
func TestCheck_ReasonTruthTable(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)

	tests := []struct {
		name   string
		mutate func(in *Input)
		want   Reason
	}{
		{"retired", func(in *Input) { in.RetiredAt = &now }, ReasonRetired},
		{"forced_rest", func(in *Input) { in.ForcedRestUntil = &future }, ReasonForcedRest},
		{"forced_recovery", func(in *Input) { in.ForcedRecoveryUntil = &future }, ReasonForcedRecovery},
		{"upcoming_fight", func(in *Input) { in.UpcomingFight = true }, ReasonUpcomingFight},
		{"fatigued", func(in *Input) { in.FatigueScore = ExhaustionThreshold }, ReasonFatigued},
		{"unhealthy", func(in *Input) { in.Health = MinHealthThreshold - 1 }, ReasonUnhealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := base(now)
			tt.mutate(&in)
			ok, reason := Check(in)
			if ok {
				t.Fatalf("expected blocked by %q, boxer passed", tt.want)
			}
			if reason != tt.want {
				t.Fatalf("reason = %q, want %q", reason, tt.want)
			}
		})
	}
}

// TestCheck_FirstMissWins verifies check order: earlier reasons win.
func TestCheck_FirstMissWins(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	in := base(now)
	restEnd := now.Add(time.Hour)
	in.RetiredAt = &now           // retired (first)
	in.ForcedRestUntil = &restEnd // forced_rest (second)
	in.FatigueScore = ExhaustionThreshold

	ok, reason := Check(in)
	if ok {
		t.Fatal("expected blocked")
	}
	if reason != ReasonRetired {
		t.Fatalf("reason = %q, want first miss %q", reason, ReasonRetired)
	}
}

// TestCheck_Boundaries pins the boundary semantics used across callers:
// health == MinHealthThreshold passes; fatigue == ExhaustionThreshold fails;
// rest/recovery timestamps exactly at now are already over (After semantics).
func TestCheck_Boundaries(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	t.Run("health at threshold passes", func(t *testing.T) {
		in := base(now)
		in.Health = MinHealthThreshold
		if ok, _ := Check(in); !ok {
			t.Fatal("health == MinHealthThreshold should be available")
		}
	})

	t.Run("fatigue at threshold blocks", func(t *testing.T) {
		in := base(now)
		in.FatigueScore = ExhaustionThreshold
		ok, reason := Check(in)
		if ok || reason != ReasonFatigued {
			t.Fatalf("fatigue == ExhaustionThreshold should block as %q, got ok=%v reason=%q", ReasonFatigued, ok, reason)
		}
	})

	t.Run("forced rest ending exactly now is over", func(t *testing.T) {
		in := base(now)
		in.ForcedRestUntil = &now
		if ok, _ := Check(in); !ok {
			t.Fatal("ForcedRestUntil == now should not block (After semantics)")
		}
	})

	t.Run("forced recovery ending exactly now is over", func(t *testing.T) {
		in := base(now)
		in.ForcedRecoveryUntil = &now
		if ok, _ := Check(in); !ok {
			t.Fatal("ForcedRecoveryUntil == now should not block (After semantics)")
		}
	})
}
