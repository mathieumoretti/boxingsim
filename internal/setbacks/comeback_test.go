package setbacks

import "testing"

func TestCanComeback(t *testing.T) {
	pass := ComebackInput{
		Potential:            70,
		Age:                  30,
		CurrentRank:          45,
		PeakRank:             20,
		HasPriorAmbitionGoal: true,
	}

	tests := []struct {
		name string
		in   ComebackInput
		want bool
	}{
		{name: "all bounds satisfied", in: pass, want: true},
		{name: "potential below minimum", in: withPotential(pass, 64), want: false},
		{name: "age at the ceiling", in: withAge(pass, 34), want: false},
		{name: "age below the ceiling", in: withAge(pass, 33), want: true},
		{name: "rank drop smaller than required", in: withRank(pass, 28, 20), want: false}, // drop 8 < 10
		{name: "rank drop exactly required", in: withRank(pass, 30, 20), want: true},       // drop 10
		{name: "unknown peak fails closed", in: withPeak(pass, 0), want: false},
		{name: "no prior ambition goal", in: withoutPriorGoal(pass), want: false},
		{name: "unranked with unknown peak fails closed", in: ComebackInput{
			Potential: 70, Age: 30, CurrentRank: 0, PeakRank: 0, HasPriorAmbitionGoal: true,
		}, want: false},
		{name: "unranked with known peak counts as an infinite drop", in: withRank(pass, 0, 20), want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanComeback(tt.in); got != tt.want {
				t.Errorf("CanComeback(%+v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func withPotential(in ComebackInput, v float64) ComebackInput { in.Potential = v; return in }
func withAge(in ComebackInput, v int) ComebackInput           { in.Age = v; return in }
func withRank(in ComebackInput, cur, peak int) ComebackInput {
	in.CurrentRank = cur
	in.PeakRank = peak
	return in
}
func withPeak(in ComebackInput, v int) ComebackInput  { in.PeakRank = v; return in }
func withoutPriorGoal(in ComebackInput) ComebackInput { in.HasPriorAmbitionGoal = false; return in }
