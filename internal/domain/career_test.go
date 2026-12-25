package domain

import (
	"testing"
	"time"
)

func TestClassifyStage(t *testing.T) {
	tests := []struct {
		name        string
		age         int
		level       int
		totalFights int
		want        CareerStage
	}{
		{"young with no experience is rookie", 18, 1, 0, StageRookie},
		{"rookie age band with fewer than 10 fights", 21, 1, 9, StageRookie},
		{"21-year-old at 10 fights escapes rookie", 21, 1, 10, StageContender},
		{"21-year-old with 50 fights is not rookie but established", 21, 30, 50, StageEstablished},
		{"past rookie band with low stats falls back to contender", 22, 1, 9, StageContender},
		{"level at least 10 makes rising", 25, 12, 15, StageRising},
		{"level exactly 10 is at the rising threshold", 25, 10, 0, StageRising},
		{"level 11 clears the rising level threshold", 25, 11, 0, StageRising},
		{"below rising thresholds falls back to contender", 26, 8, 20, StageContender},
		{"at least 25 fights makes rising", 26, 9, 25, StageRising},
		{"26 fights clears the rising fights threshold", 26, 9, 26, StageRising},
		{"level below 20 is not established", 28, 19, 40, StageRising},
		{"level at least 20 with at least 40 fights is established", 28, 20, 40, StageEstablished},
		{"level 21 clears the established level threshold", 28, 21, 40, StageEstablished},
		{"41 fights clears the established fights threshold", 28, 20, 41, StageEstablished},
		{"fights below 40 is not established", 28, 20, 39, StageRising},
		{"mid career with low stats falls back to contender", 37, 1, 0, StageContender},
		{"veteran age overrides all other rules", 38, 0, 0, StageVeteran},
		{"old and experienced is veteran", 45, 30, 80, StageVeteran},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyStage(tt.age, tt.level, tt.totalFights); got != tt.want {
				t.Errorf("ClassifyStage(%d, %d, %d) = %q, want %q", tt.age, tt.level, tt.totalFights, got, tt.want)
			}
		})
	}
}

func TestAgeAt(t *testing.T) {
	asOf := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		age  int
		now  time.Time
		want int
	}{
		{"same instant keeps the recorded age", 21, asOf, 21},
		{"less than a full year keeps the recorded age", 21, asOf.Add(300 * 24 * time.Hour), 21},
		{"over a full year increments the age", 21, asOf.Add(400 * 24 * time.Hour), 22},
		{"never negative", 0, asOf.Add(-100 * 24 * time.Hour), 0},
		{"clamped to the maximum age", 100, asOf.Add(3000 * 24 * time.Hour), 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AgeAt(tt.age, asOf, tt.now); got != tt.want {
				t.Errorf("AgeAt(%d, asOf, now) = %d, want %d", tt.age, got, tt.want)
			}
		})
	}
}

func TestCareerStage_Valid(t *testing.T) {
	for _, s := range []CareerStage{StageRookie, StageRising, StageContender, StageEstablished, StageVeteran} {
		if !s.Valid() {
			t.Fatalf("%s should be valid", s)
		}
	}
	for _, bad := range []CareerStage{"", "legend", "ROOKIE"} {
		if bad.Valid() {
			t.Fatalf("%q should be invalid", bad)
		}
	}
}
