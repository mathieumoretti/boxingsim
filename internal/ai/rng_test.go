package ai

import (
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
)

func TestRng_DeterministicSequence(t *testing.T) {
	a := NewRng(12345)
	b := NewRng(12345)
	for i := 0; i < 20; i++ {
		if a.Float64() != b.Float64() {
			t.Fatal("same seed produced different Float64 sequences")
		}
	}
}

func TestSeedForBoxer_Formula(t *testing.T) {
	if got := SeedForBoxer(7, 42); got != 7*1000+42 {
		t.Fatalf("SeedForBoxer(7,42) = %d, want %d", got, 7*1000+42)
	}
}

func TestSeedAt_MatchesSeedForBoxer(t *testing.T) {
	// A game time 100 hours past the Unix epoch; the +59s must fall in the same hour bucket.
	gt := domain.FromTime(time.Unix(100*3600+59, 0))
	boxerID := domain.BoxerID(5)
	if got, want := SeedAt(boxerID, gt), SeedForBoxer(5, 100); got != want {
		t.Fatalf("SeedAt(5, gt) = %d, want SeedForBoxer(5,100) = %d", got, want)
	}
}

func TestPick_Bounds(t *testing.T) {
	r := NewRng(1)
	for n := 1; n <= 5; n++ {
		for i := 0; i < 50; i++ {
			v := r.Pick(n)
			if v < 0 || v >= n {
				t.Fatalf("Pick(%d) = %d out of [0,%d)", n, v, n)
			}
		}
	}
	if r.Pick(0) != 0 || r.Pick(-1) != 0 {
		t.Fatal("Pick(<=0) must return 0")
	}
}

func TestJitter_WithinBounds(t *testing.T) {
	base := time.Hour
	pct := 10
	lo, hi := 54*time.Minute, 66*time.Minute
	for seed := int64(0); seed < 20; seed++ {
		got := NewRng(seed).Jitter(base, pct)
		if got < lo || got > hi {
			t.Fatalf("Jitter(base=%v, pct=%d) = %v outside [%v, %v]", base, pct, got, lo, hi)
		}
	}
}
