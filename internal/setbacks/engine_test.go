package setbacks

import (
	"slices"
	"testing"
)

// branches extracts the branch ids from an Outcome for set comparison.
func branches(o Outcome) []string {
	out := make([]string, 0, len(o.Reactions))
	for _, r := range o.Reactions {
		out = append(out, r.Branch)
	}
	return out
}

// avoidExtend reports whether any reaction carries the extended-window flag.
func avoidExtend(o Outcome) bool {
	return slices.ContainsFunc(o.Reactions, func(r Reaction) bool { return r.AvoidExtend })
}

func TestEvaluate(t *testing.T) {
	tests := []struct {
		name         string
		in           Input
		wantType     string
		wantBranches []string
		wantAvoidExt bool
	}{
		{
			name:         "win is not a setback",
			in:           Input{Lost: false, TotalLossesAfter: 3},
			wantType:     "",
			wantBranches: []string{},
		},
		{
			name:         "draw is not a loss",
			in:           Input{Lost: false, WinnerPreRank: 5, LoserPreRank: 9, TotalLossesAfter: 2},
			wantType:     "",
			wantBranches: []string{},
		},
		{
			name: "first loss with neutral persona has no branches",
			in: Input{
				Lost: true, TotalLossesAfter: 1,
				Ambition: 50, Caution: 50, Discipline: 50,
			},
			wantType:     TypeFirstLoss,
			wantBranches: []string{},
		},
		{
			name: "upset with high ambition revises goals",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 2, Ambition: 70, Caution: 50, Discipline: 50,
			},
			wantType:     TypeUpset,
			wantBranches: []string{BranchGoalRevision},
		},
		{
			name: "sub-threshold rank gap with first loss nudges training",
			in: Input{
				Lost: true, WinnerPreRank: 8, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 1, Ambition: 50, Caution: 50, Discipline: 30,
			},
			wantType:     TypeFirstLoss,
			wantBranches: []string{BranchTrainingNudge},
		},
		{
			name: "upset with high caution avoids high-risk opponents",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 2, Ambition: 50, Caution: 70, Discipline: 50,
			},
			wantType:     TypeUpset,
			wantBranches: []string{BranchAvoidance},
			wantAvoidExt: false,
		},
		{
			name: "upset on a three-loss slide extends avoidance",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 3, Ambition: 50, Caution: 50, Discipline: 50,
			},
			wantType:     TypeUpset,
			wantBranches: []string{BranchAvoidance},
			wantAvoidExt: true,
		},
		{
			name: "reactions are additive across branches",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 4, Ambition: 70, Caution: 70, Discipline: 50,
			},
			wantType:     TypeUpset,
			wantBranches: []string{BranchGoalRevision, BranchAvoidance},
			wantAvoidExt: true,
		},
		{
			name: "broken streak with high ambition is acknowledged only",
			in: Input{
				Lost: true, TotalLossesAfter: 7, StreakBeforeFight: 3,
				Ambition: 70, Caution: 50, Discipline: 50,
			},
			wantType:     TypeStreakBroken,
			wantBranches: []string{BranchAcknowledgment},
		},
		{
			name: "broken streak with low ambition revises goals",
			in: Input{
				Lost: true, TotalLossesAfter: 7, StreakBeforeFight: 3,
				Ambition: 30, Caution: 50, Discipline: 50,
			},
			wantType:     TypeStreakBroken,
			wantBranches: []string{BranchGoalRevision},
		},
		{
			name: "loss without upset, first loss, or streak threshold is no setback",
			in: Input{
				Lost: true, TotalLossesAfter: 5, StreakBeforeFight: 2,
				Ambition: 50, Caution: 50, Discipline: 50,
			},
			wantType:     "",
			wantBranches: []string{},
		},
		{
			name: "first-loss upset does not extend the window",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 1, Ambition: 70, Caution: 70, Discipline: 50,
			},
			wantType:     TypeUpset,
			wantBranches: []string{BranchGoalRevision, BranchAvoidance},
			wantAvoidExt: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(tt.in)
			if got.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", got.Type, tt.wantType)
			}
			if !slices.Equal(gotBranchesSorted(got), tt.wantBranches) {
				t.Errorf("branches = %v, want %v", branches(got), tt.wantBranches)
			}
			if gotAvoidExt := avoidExtend(got); gotAvoidExt != tt.wantAvoidExt {
				t.Errorf("AvoidExtend = %v, want %v", gotAvoidExt, tt.wantAvoidExt)
			}
			if got.Reactions == nil && tt.wantType != "" {
				t.Error("Reactions is nil, want non-nil empty slice when nothing matched")
			}
		})
	}
}

// gotBranchesSorted returns the reaction branches in canonical table order so
// set comparison is stable regardless of emission order.
func gotBranchesSorted(o Outcome) []string {
	order := []string{BranchGoalRevision, BranchAvoidance, BranchTrainingNudge, BranchAcknowledgment}
	got := branches(o)
	slices.SortStableFunc(got, func(a, b string) int {
		return slices.Index(order, a) - slices.Index(order, b)
	})
	return got
}

func TestEvaluate_UpsetRequiresBothRanks(t *testing.T) {
	tests := []struct {
		name     string
		in       Input
		wantType string
	}{
		{
			name: "unranked winner is never an upset",
			in: Input{
				Lost: true, WinnerPreRank: 0, LoserPreRank: 10, UpsetMinRankGap: 3,
				TotalLossesAfter: 4, StreakBeforeFight: 0,
			},
			wantType: "", // not first loss (losses>1), no streak
		},
		{
			name: "unranked loser is never an upset",
			in: Input{
				Lost: true, WinnerPreRank: 6, LoserPreRank: 0, UpsetMinRankGap: 3,
				TotalLossesAfter: 1,
			},
			wantType: TypeFirstLoss, // falls through to first_loss
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(tt.in)
			if got.Type == TypeUpset {
				t.Errorf("Type = %q, want never upset", got.Type)
			}
			if got.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", got.Type, tt.wantType)
			}
		})
	}
}
