package main

import (
	"testing"

	"github.com/mormm/boxing/internal/seeding"
)

// TestGetWorldSeedFromArgs pins the --seed operator surface: both the
// `--seed N` and `--seed=N` forms parse, an absent flag falls back to the
// documented default, and a bad/overflow value degrades to that default
// rather than panicking. An explicit 0 is a valid seed, distinct from absent.
func TestGetWorldSeedFromArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int64
	}{
		{"space form", []string{"population", "--seed", "7"}, 7},
		{"equals form", []string{"population", "--seed=42"}, 42},
		{"absent falls back to default", []string{"population"}, seeding.DefaultWorldSeed},
		{"empty args fall back to default", []string{}, seeding.DefaultWorldSeed},
		// Review Focus #1: bad value → default, no panic.
		{"non-numeric value falls back to default", []string{"--seed", "abc"}, seeding.DefaultWorldSeed},
		{"overflow value falls back to default", []string{"--seed", "999999999999999999999"}, seeding.DefaultWorldSeed},
		// Review Focus #2: explicit 0 is valid, NOT treated as absent.
		{"explicit zero is a valid seed", []string{"--seed", "0"}, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := getWorldSeedFromArgs(tc.args); got != tc.want {
				t.Errorf("getWorldSeedFromArgs(%v) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}
