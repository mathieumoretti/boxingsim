package seeding

import "testing"

func TestGenerateAge_Deterministic(t *testing.T) {
	pairs := []struct {
		worldSeed int64
		boxerID   int
		level     int
		fights    int
	}{
		{7, 42, 1, 0},
		{1, 5, 12, 30},
	}
	for _, p := range pairs {
		a := GenerateAge(p.worldSeed, p.boxerID, p.level, p.fights)
		b := GenerateAge(p.worldSeed, p.boxerID, p.level, p.fights)
		if a != b {
			t.Fatalf("GenerateAge not deterministic: %d != %d (seed=%d id=%d level=%d fights=%d)",
				a, b, p.worldSeed, p.boxerID, p.level, p.fights)
		}
	}
}

func TestGenerateAge_Sensitive(t *testing.T) {
	// A different world seed must (with high probability) give a different age.
	// (Adjacent seeds 1/2 collide after the [17,40] clamp; seed 10 does not.)
	if a, b := GenerateAge(1, 42, 1, 0), GenerateAge(10, 42, 1, 0); a == b {
		t.Fatalf("world seeds 1 and 10 both give age %d for boxer 42; widen the seed gap", a)
	}
	// A different boxer must (with high probability) give a different age.
	if a, b := GenerateAge(1, 42, 1, 0), GenerateAge(1, 43, 1, 0); a == b {
		t.Fatalf("boxers 42 and 43 both get age %d in world 1; widen the id gap", a)
	}
}

func TestGenerateAge_Range(t *testing.T) {
	levels := []int{0, 1, 5, 10, 20, 40}
	fights := []int{0, 10, 25, 40, 60}
	for seed := int64(1); seed <= 5; seed++ {
		for id := 1; id <= 50; id++ {
			for _, level := range levels {
				for _, totalFights := range fights {
					age := GenerateAge(seed, id, level, totalFights)
					if age < 17 || age > 40 {
						t.Fatalf("GenerateAge(%d, %d, %d, %d) = %d; want within [17, 40]",
							seed, id, level, totalFights, age)
					}
				}
			}
		}
	}
}

func TestGenerateAge_OlderWithCareer(t *testing.T) {
	young := GenerateAge(1, 7, 1, 0)
	veteran := GenerateAge(1, 7, 30, 60)
	if veteran <= young {
		t.Fatalf("expected level 30 / 60 fights to be older than level 1 / 0 fights: got %d <= %d", veteran, young)
	}
}
