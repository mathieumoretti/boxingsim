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

func TestAllSubsystems_ClosedSet(t *testing.T) {
	all := AllSubsystems()
	want := []Subsystem{
		"persona_generation", "development", "goals", "decision_scoring", "matchmaking",
		"condition", "retirement", "fight_execution", "setbacks", "milestones", "rivalries",
	}
	if len(all) != len(want) {
		t.Fatalf("expected %d subsystems, got %d: %v", len(want), len(all), all)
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

func TestConditionSubsystemIsInClosedSet(t *testing.T) {
	if !SubsystemCondition.Valid() {
		t.Fatal("SubsystemCondition should be valid")
	}
	found := false
	for _, s := range AllSubsystems() {
		if s == SubsystemCondition {
			found = true
		}
	}
	if !found {
		t.Fatal("AllSubsystems() must include condition")
	}
	if v, err := Version(SubsystemCondition); err != nil || v != "1.0.0" {
		t.Fatalf("Version(condition) = %q, %v; want \"1.0.0\", nil", v, err)
	}
}

func TestMilestonesSubsystemIsInClosedSet(t *testing.T) {
	if !SubsystemMilestones.Valid() {
		t.Fatal("SubsystemMilestones should be valid")
	}
	found := false
	for _, s := range AllSubsystems() {
		if s == SubsystemMilestones {
			found = true
		}
	}
	if !found {
		t.Fatal("AllSubsystems() must include milestones")
	}
	if v, err := Version(SubsystemMilestones); err != nil || v != "1.0.0" {
		t.Fatalf("Version(milestones) = %q, %v; want \"1.0.0\", nil", v, err)
	}
}

func TestRivalriesSubsystemIsInClosedSet(t *testing.T) {
	if !SubsystemRivalries.Valid() {
		t.Fatal("SubsystemRivalries should be valid")
	}
	found := false
	for _, s := range AllSubsystems() {
		if s == SubsystemRivalries {
			found = true
		}
	}
	if !found {
		t.Fatal("AllSubsystems() must include rivalries")
	}
	if v, err := Version(SubsystemRivalries); err != nil || v != "1.0.0" {
		t.Fatalf("Version(rivalries) = %q, %v; want \"1.0.0\", nil", v, err)
	}
}

func TestSetbacksSubsystemIsInClosedSet(t *testing.T) {
	if !SubsystemSetbacks.Valid() {
		t.Fatal("SubsystemSetbacks should be valid")
	}
	found := false
	for _, s := range AllSubsystems() {
		if s == SubsystemSetbacks {
			found = true
		}
	}
	if !found {
		t.Fatal("AllSubsystems() must include setbacks")
	}
	if v, err := Version(SubsystemSetbacks); err != nil || v != "1.0.0" {
		t.Fatalf("Version(setbacks) = %q, %v; want \"1.0.0\", nil", v, err)
	}
}
