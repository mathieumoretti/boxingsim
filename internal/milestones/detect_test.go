package milestones

import "testing"

// MAT-199: the pure detector must return exactly the milestones crossed by
// one fight, in the fixed order first_win → first_ko → streak_N →
// loss_to_higher_ranked.

func TestDetect(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		won  bool
		byKO bool
		draw bool
		want []Milestone
	}{
		{
			name: "first pro win",
			in:   Input{WinsBefore: 0, LossesBefore: 0, Knockouts: 0, ConsecutiveWins: 1},
			won:  true,
			want: []Milestone{{Kind: KindFirstWin}},
		},
		{
			name: "first knockout win",
			in:   Input{WinsBefore: 5, LossesBefore: 1, Knockouts: 0, ConsecutiveWins: 1},
			won:  true,
			byKO: true,
			want: []Milestone{{Kind: KindFirstKO}},
		},
		{
			name: "veteran decision win is not a first KO",
			in:   Input{WinsBefore: 5, LossesBefore: 1, Knockouts: 3, ConsecutiveWins: 1},
			won:  true,
			want: nil,
		},
		{
			name: "streak of 3 fires once at the crossing",
			in:   Input{WinsBefore: 2, LossesBefore: 0, Knockouts: 1, ConsecutiveWins: 3},
			won:  true,
			want: []Milestone{{Kind: KindStreak3, Streak: 3}},
		},
		{
			name: "streak of 4 does not refire",
			in:   Input{WinsBefore: 6, LossesBefore: 0, Knockouts: 2, ConsecutiveWins: 4},
			won:  true,
			want: nil,
		},
		{
			name: "loss to higher-ranked boxer",
			in:   Input{WinsBefore: 10, LossesBefore: 3, Knockouts: 4, RankGapToOpponent: 5, ConsecutiveWins: 0},
			won:  false,
			want: []Milestone{{Kind: KindLossToHigherRanked}},
		},
		{
			name: "loss with no rank gap",
			in:   Input{WinsBefore: 10, LossesBefore: 4, Knockouts: 4, RankGapToOpponent: 0, ConsecutiveWins: 0},
			won:  false,
			want: nil,
		},
		{
			name: "draw produces nothing",
			in:   Input{WinsBefore: 10, LossesBefore: 5, Knockouts: 4, RankGapToOpponent: 7, ConsecutiveWins: 0},
			draw: true,
			want: nil,
		},
		{
			name: "veteran win produces nothing",
			in:   Input{WinsBefore: 9, LossesBefore: 2, Knockouts: 4, RankGapToOpponent: 0, ConsecutiveWins: 1},
			won:  true,
			want: nil,
		},
		{
			name: "multi-crossing win keeps fixed order",
			in:   Input{WinsBefore: 0, LossesBefore: 0, Knockouts: 0, ConsecutiveWins: StreakTarget},
			won:  true,
			byKO: true,
			want: []Milestone{
				{Kind: KindFirstWin},
				{Kind: KindFirstKO},
				{Kind: KindStreak3, Streak: StreakTarget},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Detect(tc.in, tc.won, tc.byKO, tc.draw)
			if len(got) != len(tc.want) {
				t.Fatalf("Detect() = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("milestone[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// The "decision win is not a first KO" case above intentionally has
// WinsBefore=0 (first career win) — this pins that byKO=false never yields
// KindFirstKO even when it is the boxer's first win.
func TestDetect_FirstWinOnly_NoFalseKO(t *testing.T) {
	got := Detect(Input{WinsBefore: 0, ConsecutiveWins: 1}, true, false, false)
	if len(got) != 1 || got[0].Kind != KindFirstWin {
		t.Fatalf("got %v, want exactly [first_win]", got)
	}
}

func TestDetect_KindConstants(t *testing.T) {
	if KindFirstWin != "first_win" || KindFirstKO != "first_ko" ||
		KindStreak3 != "streak_3" || KindLossToHigherRanked != "loss_to_higher_ranked" {
		t.Errorf("kind constants drifted: %q %q %q %q", KindFirstWin, KindFirstKO, KindStreak3, KindLossToHigherRanked)
	}
	if Version != "1.0.0" {
		t.Errorf("Version = %q, want 1.0.0", Version)
	}
}
