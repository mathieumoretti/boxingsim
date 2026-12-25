package ai_test

import (
	"testing"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/retirement"
)

// TestRetirementSubsystemRegistered pins the MAT-187 subsystem in the closed
// set: it must be valid, resolve to its own engine version, and appear in the
// declaration-ordered list. (External test package: `retirement` imports `ai`,
// so an in-package test would form an import cycle.)
func TestRetirementSubsystemRegistered(t *testing.T) {
	if !ai.SubsystemRetirement.Valid() {
		t.Fatalf("ai.SubsystemRetirement.Valid() = false, want true")
	}

	v, err := ai.Version(ai.SubsystemRetirement)
	if err != nil {
		t.Fatalf("ai.Version(SubsystemRetirement) error = %v, want nil", err)
	}
	if v != retirement.Version {
		t.Fatalf("ai.Version(SubsystemRetirement) = %q, want %q", v, retirement.Version)
	}
	if v != ai.VersionRetirement {
		t.Fatalf("ai.Version(SubsystemRetirement) = %q, want constant %q", v, ai.VersionRetirement)
	}

	found := false
	for _, s := range ai.AllSubsystems() {
		if s == ai.SubsystemRetirement {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ai.AllSubsystems() = %v, missing SubsystemRetirement", ai.AllSubsystems())
	}
}
