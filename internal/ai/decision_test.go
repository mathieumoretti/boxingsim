package ai

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/domain"
)

func TestDecide_NoCandidates(t *testing.T) {
	if _, err := Decide(Snapshot{}, NewRng(1)); !errors.Is(err, ErrNoCandidates) {
		t.Fatalf("want ErrNoCandidates, got %v", err)
	}
}

func TestDecide_UniqueMaxIgnoresRng(t *testing.T) {
	snap := Snapshot{Candidates: []Candidate{{"a", 0.3}, {"b", 0.9}, {"c", 0.5}}}
	rng := NewRng(42)
	d, err := Decide(snap, rng)
	if err != nil {
		t.Fatal(err)
	}
	if d.Chosen != "b" {
		t.Fatalf("Chosen = %q, want \"b\"", d.Chosen)
	}
	// The RNG must be untouched: the next draw equals a fresh RNG's first draw.
	if rng.Float64() != NewRng(42).Float64() {
		t.Fatal("Decide consumed the RNG for a non-tied decision")
	}
}

func TestDecide_ReplayTieIsDeterministic(t *testing.T) {
	snap := Snapshot{Candidates: []Candidate{{"a", 0.5}, {"b", 0.5}, {"c", 0.3}}}
	first, err := Decide(snap, NewRng(7))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		again, err := Decide(snap, NewRng(7))
		if err != nil {
			t.Fatal(err)
		}
		if again.Chosen != first.Chosen || !reflect.DeepEqual(again.Utilities, first.Utilities) {
			t.Fatalf("replay not deterministic: %+v vs %+v", again, first)
		}
	}
	// Full vector is present over every candidate.
	if len(first.Utilities) != 3 {
		t.Fatalf("Utilities should cover all 3 candidates, got %d", len(first.Utilities))
	}
}

func TestDecide_TieBreakDependsOnSeed(t *testing.T) {
	snap := Snapshot{Candidates: []Candidate{{"a", 0.5}, {"b", 0.5}}}
	seen := map[string]bool{}
	for seed := int64(0); seed < 200; seed++ {
		d, err := Decide(snap, NewRng(seed))
		if err != nil {
			t.Fatal(err)
		}
		seen[d.Chosen] = true
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("seed should select both tied actions over many seeds, got %v", seen)
	}
}

func TestNewDecisionRecord_Deterministic(t *testing.T) {
	gt := domain.FromTime(time.Unix(100*3600, 0))
	snap := Snapshot{Candidates: []Candidate{{"a", 0.5}, {"b", 0.5}}}
	d, err := Decide(snap, NewRng(7))
	if err != nil {
		t.Fatal(err)
	}
	r1, err := NewDecisionRecord(domain.BoxerID(5), gt, SubsystemGoals, snap, d)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := NewDecisionRecord(domain.BoxerID(5), gt, SubsystemGoals, snap, d)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r1, r2) {
		t.Fatalf("records differ: %+v vs %+v", r1, r2)
	}
}

func TestNewDecisionRecord_StampInvariant(t *testing.T) {
	gt := domain.FromTime(time.Unix(100*3600, 0))
	snap := Snapshot{Candidates: []Candidate{{"a", 1.0}}}
	d, _ := Decide(snap, NewRng(1))
	rec, err := NewDecisionRecord(domain.BoxerID(5), gt, SubsystemGoals, snap, d)
	if err != nil {
		t.Fatal(err)
	}
	if rec.EngineVersion != VersionGoals {
		t.Fatalf("EngineVersion = %q, want %q", rec.EngineVersion, VersionGoals)
	}
	if rec.Seed != SeedForBoxer(5, 100) {
		t.Fatalf("Seed = %d, want %d", rec.Seed, SeedForBoxer(5, 100))
	}
	if !reflect.DeepEqual(rec.Inputs, snap.Inputs()) {
		t.Fatal("Inputs != snapshot.Inputs()")
	}
}

func TestNewDecisionRecord_InvalidSubsystem(t *testing.T) {
	gt := domain.FromTime(time.Unix(0, 0))
	if _, err := NewDecisionRecord(domain.BoxerID(1), gt, Subsystem("bogus"), Snapshot{}, Decision{}); !errors.Is(err, ErrUnknownSubsystem) {
		t.Fatalf("want ErrUnknownSubsystem, got %v", err)
	}
}
