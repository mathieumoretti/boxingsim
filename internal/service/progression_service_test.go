package service

import (
	"math"
	"testing"

	"github.com/mormm/boxing/internal/platform/logger"
)

func TestCalculateDiminishingReturnsQuadraticCurve(t *testing.T) {
	svc := NewProgressionService(logger.New("progression_curve_test"))
	cases := []struct {
		stat float64
		want float64
	}{
		{0, 1.0},   // no progress yet: full gain
		{50, 0.25}, // quadratic: ((100-50)/100)^2
		{90, 0.01}, // near cap: hard
		{100, 0.0}, // at cap: no gain (100 is the best)
		{150, 0.0}, // above cap: clamped to 0
		{-5, 1.0},  // below 0: clamped to 1
	}
	for _, tc := range cases {
		got := svc.CalculateDiminishingReturns(tc.stat)
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("CalculateDiminishingReturns(%v) = %v, want %v", tc.stat, got, tc.want)
		}
	}
}
