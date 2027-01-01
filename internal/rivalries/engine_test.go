package rivalries

import (
	"testing"
	"time"
)

// MAT-205: the rivalry rule table is pure and deterministic. These tests walk
// every rule, the priority order between them, and the predicate boundaries.

func activeExisting(intensity, fightsSince int) *ExistingRivalry {
	return &ExistingRivalry{
		Intensity:     intensity,
		State:         "active",
		CreatedGameAt: time.Now().Add(-time.Duration(fightsSince) * 24 * time.Hour),
		UpdatedGameAt: time.Now(),
		FightsSince:   fightsSince,
	}
}

func TestEvaluate_NoOpOnDraw(t *testing.T) {
	out := Evaluate(Input{
		Draw:          true,
		CloseDecision: true,
	})
	if out.Kind != "" {
		t.Fatalf("draw must be a no-op, got %+v", out)
	}
}

func TestEvaluate_NoOpWithoutTriggers(t *testing.T) {
	out := Evaluate(Input{ // decisive non-close fight, no existing rivalry, uncompetitive loser
		WinnerID: 1, LoserID: 2,
		LoserAggression: 50, LoserDiscipline: 50, LoserAmbition: 50,
	})
	if out.Kind != "" {
		t.Fatalf("untriggering fight must be a no-op, got %+v", out)
	}
}

func TestEvaluate_RuleTable(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want Outcome
	}{
		{
			name: "R2 high stakes beats R1 close decision (form intensity 3)",
			in: Input{
				WinnerID: 1, LoserID: 2,
				CloseDecision: true, BothRankedTop20: true, // non-KO by default here
				LoserAggression: 80,
			},
			want: Outcome{Kind: "form", Intensity: 3, Rule: "R2_high_stakes"},
		},
		{
			name: "R1 close decision forms intensity 2",
			in: Input{
				WinnerID: 1, LoserID: 2,
				CloseDecision:   true,
				LoserAggression: 50, // uncompetitive loser so R3 cannot also fire
			},
			want: Outcome{Kind: "form", Intensity: 2, Rule: "R1_close_decision"},
		},
		{
			name: "R2 does not fire on a knockout even with top-20 ranks",
			in: Input{
				WinnerID: 1, LoserID: 2,
				IsKnockout: true, BothRankedTop20: true,
				LoserAggression: 50,
			},
			want: Outcome{Kind: "", Intensity: 0, Rule: ""}, // KO is not "close"; R1 needs CloseDecision
		},
		{
			name: "R3 competitive loser narrow decision forms intensity 2",
			in: Input{
				WinnerID: 1, LoserID: 2,
				// NOT a close decision (so R1 cannot fire): the competitive
				// predicate is what forms the rivalry.
				LoserAggression: CompetitiveAggression, // boundary: exactly 70 fires
			},
			want: Outcome{Kind: "form", Intensity: 2, Rule: "R3_competitive_loss"},
		},
		{
			name: "R3 competitive via discipline+ambition combo",
			in: Input{
				WinnerID: 1, LoserID: 2,
				LoserAggression: 69, // below aggression threshold
				LoserDiscipline: CompetitiveDisciplineAmbition,
				LoserAmbition:   CompetitiveDisciplineAmbition,
			},
			want: Outcome{Kind: "form", Intensity: 2, Rule: "R3_competitive_loss"},
		},
		{
			name: "R3 below both thresholds does not fire",
			in: Input{
				WinnerID: 1, LoserID: 2,
				CloseDecision:   true,
				LoserAggression: 69,
				LoserDiscipline: 69,
				LoserAmbition:   69,
			},
			want: Outcome{Kind: "form", Intensity: 2, Rule: "R1_close_decision"}, // R1 still fires (close decision)
		},
		{
			name: "R5 rematch escalates intensity",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Rematch:  true,
				Existing: activeExisting(2, 1),
			},
			want: Outcome{Kind: "escalate", Intensity: 3, Rule: "R5_rematch"},
		},
		{
			name: "R5 rematch caps at max intensity but still escalates (rematch bookkeeping)",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Rematch:  true,
				Existing: activeExisting(MaxIntensity, 1),
			},
			want: Outcome{Kind: "escalate", Intensity: MaxIntensity, Rule: "R5_rematch"},
		},
		{
			name: "R7 expire wins over decay when both thresholds passed (non-rematch fight)",
			in: Input{
				WinnerID: 1, LoserID: 2,
				// Rematch=false: expiry counts non-pair fights; FightsSince
				// here is the service's count of pair-silent elapsed fights.
				Existing: activeExisting(3, ExpireAfterFights),
			},
			want: Outcome{Kind: "expire", Intensity: 0, Rule: "R7_expire"},
		},
		{
			name: "R6 decay steps intensity down after threshold",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Existing: activeExisting(3, DecayAfterFights),
			},
			want: Outcome{Kind: "decay", Intensity: 2, Rule: "R6_decay"},
		},
		{
			name: "R6 decay never goes below intensity 1 (before expiry threshold)",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Existing: activeExisting(1, DecayAfterFights), // < ExpireAfterFights
			},
			want: Outcome{Kind: "", Intensity: 0, Rule: ""}, // intensity already 1; nothing to decay
		},
		{
			name: "expired rivalry is inert",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Existing: &ExistingRivalry{Intensity: 2, State: "expired", FightsSince: 0},
			},
			want: Outcome{Kind: "", Intensity: 0, Rule: ""},
		},
		{
			name: "existing rivalry below decay threshold is inert",
			in: Input{
				WinnerID: 1, LoserID: 2,
				Existing: activeExisting(3, DecayAfterFights-1),
			},
			want: Outcome{Kind: "", Intensity: 0, Rule: ""},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Evaluate(tc.in)
			if got.Kind != tc.want.Kind || got.Intensity != tc.want.Intensity || got.Rule != tc.want.Rule {
				t.Fatalf("Evaluate() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEvaluate_Deterministic(t *testing.T) {
	in := Input{WinnerID: 1, LoserID: 2, CloseDecision: true, LoserAggression: 80}
	first := Evaluate(in)
	for i := 0; i < 100; i++ {
		if got := Evaluate(in); got != first {
			t.Fatalf("Evaluate not deterministic: run %d = %+v, want %+v", i, got, first)
		}
	}
}
