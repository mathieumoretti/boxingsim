package ai

import (
	"errors"
	"testing"
)

func TestVersion_ReturnsConstantPerSubsystem(t *testing.T) {
	for sub, want := range map[Subsystem]string{
		SubsystemPersonaGeneration: VersionPersonaGeneration,
		SubsystemDevelopment:       VersionDevelopment,
		SubsystemGoals:             VersionGoals,
		SubsystemDecisionScoring:   VersionDecisionScoring,
		SubsystemMatchmaking:       VersionMatchmaking,
	} {
		got, err := Version(sub)
		if err != nil {
			t.Fatalf("Version(%s) unexpected error: %v", sub, err)
		}
		if got != want {
			t.Fatalf("Version(%s) = %q, want %q", sub, got, want)
		}
	}
}

func TestVersion_UnknownSubsystem(t *testing.T) {
	if _, err := Version(Subsystem("bogus")); !errors.Is(err, ErrUnknownSubsystem) {
		t.Fatalf("want ErrUnknownSubsystem, got %v", err)
	}
}

func TestSubsystem_Valid(t *testing.T) {
	for _, sub := range AllSubsystems() {
		if !sub.Valid() {
			t.Fatalf("expected %q to be valid", sub)
		}
	}
	if Subsystem("bogus").Valid() {
		t.Fatal("expected \"bogus\" to be invalid")
	}
}

func TestAllSubsystems_ClosedSetOfFive(t *testing.T) {
	all := AllSubsystems()
	if len(all) != 5 {
		t.Fatalf("expected 5 subsystems, got %d", len(all))
	}
	want := []Subsystem{
		"persona_generation", "development", "goals", "decision_scoring", "matchmaking",
	}
	seen := map[Subsystem]bool{}
	for _, s := range all {
		seen[s] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("missing subsystem %q in %v", w, all)
		}
	}
}
