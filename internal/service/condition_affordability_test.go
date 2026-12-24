package service

import (
	"math"
	"testing"
)

func TestAffordableTrainHours(t *testing.T) {
	cases := []struct {
		name        string
		energy      float64
		costPerHour int
		planHours   float64
		wantHours   float64
		wantOK      bool
	}{
		{"capped to what the boxer can pay", 100, 15, 8, 100.0 / 15.0, true},
		{"plan already affordable", 100, 15, 2, 2.0, true},
		{"too small becomes idle", 10, 15, 8, 10.0 / 15.0, false},
		{"zero cost is always affordable", 100, 0, 8, 8.0, true},
		{"exactly one hour is worth scheduling", 15, 15, 8, 1.0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotHours, gotOK := affordableTrainHours(tc.energy, tc.costPerHour, tc.planHours)
			if math.Abs(gotHours-tc.wantHours) > 1e-9 {
				t.Fatalf("hours = %v, want %v", gotHours, tc.wantHours)
			}
			if gotOK != tc.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tc.wantOK)
			}
		})
	}
}
