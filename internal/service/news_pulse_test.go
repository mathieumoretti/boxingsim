package service

import "testing"

func TestFormatWorldPulse(t *testing.T) {
	tests := []struct {
		name   string
		counts map[string]int
		want   string
	}{
		{
			name:   "empty window yields quiet world",
			counts: map[string]int{},
			want:   QuietWorldPulse,
		},
		{
			name:   "zero counts yield quiet world",
			counts: map[string]int{"fight_result": 0, "retirement": 0},
			want:   QuietWorldPulse,
		},
		{
			name:   "single fight completed is singular",
			counts: map[string]int{"fight_result": 1},
			want:   "1 fight completed",
		},
		{
			name:   "fights plural with count",
			counts: map[string]int{"fight_result": 12},
			want:   "12 fights completed",
		},
		{
			name:   "upsets fold into fight outcomes",
			counts: map[string]int{"fight_result": 10, "upset": 2},
			want:   "12 fights completed",
		},
		{
			name:   "retirement only is singular",
			counts: map[string]int{"retirement": 1},
			want:   "1 retirement",
		},
		{
			name:   "ticket example format with both segments",
			counts: map[string]int{"fight_result": 12, "retirement": 1},
			want:   "12 fights completed · 1 retirement",
		},
		{
			name:   "segment order stable regardless of map iteration",
			counts: map[string]int{"retirement": 3, "upset": 1, "rank_movement": 9},
			want:   "1 fight completed · 3 retirements",
		},
		{
			name:   "unsummarized types only yield quiet world",
			counts: map[string]int{"rank_movement": 5, "goal_achieved": 2},
			want:   QuietWorldPulse,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatWorldPulse(tc.counts); got != tc.want {
				t.Errorf("FormatWorldPulse(%v) = %q, want %q", tc.counts, got, tc.want)
			}
		})
	}
}
